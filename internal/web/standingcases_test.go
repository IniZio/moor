package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// standingWords are the words the saved task of these tests writes its cases in.
var standingWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Fail", Outcome: domain.OutcomeFail},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// declaresCases is the outputs block of a saved task that publishes a report and a cases table, and takes its check from the table.
func declaresCases(t *testing.T) domain.TaskSpec {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "result", Type: domain.ColumnChoice, Of: standingWords},
			{Name: "reason", Type: domain.ColumnText, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Blocked"}},
		}},
	}, "cases.result")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return domain.TaskSpec{Name: "Checks", Outputs: d}
}

// declaresNothing is a saved task with a results key and no outputs.
func declaresNothing() domain.TaskSpec {
	return domain.TaskSpec{Name: "Checks", Results: standingWords}
}

// standingRow is one case of a run: the word it wrote and, for a blocked case, the reason.
type standingRow struct{ Case, Result, Reason string }

// standingRows are the cases of run id. The run 13 passes the export that the other runs fail.
func standingRows(id domain.TaskID) []standingRow {
	export := "Fail"
	if id == "13" {
		export = "Pass"
	}
	return []standingRow{
		{"login", "Pass", ""}, {"export", export, ""}, {"deploy", "Blocked", "waiting for the staging key"}, {"billing", "Looks off", ""},
	}
}

// declaredVersions are a run's versions under spec: the report it published first and the cases table moor drew after it.
func declaredVersions(t *testing.T, spec domain.TaskSpec, id domain.TaskID) []domain.ResultVersion {
	t.Helper()
	var data []map[string]string
	for _, r := range standingRows(id) {
		row := map[string]string{"case": r.Case, "result": r.Result}
		if r.Reason != "" {
			row["reason"] = r.Reason
		}
		data = append(data, row)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := spec.Outputs.Check("cases", "cases.json", raw, func(string) bool { return false }, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	return []domain.ResultVersion{
		{Task: id, N: 1, Output: "report", Line: "fail: 1 of 4 cases", Summary: "# Checks\n\nOne case failed and one is blocked.\n"},
		{Task: id, N: 2, Output: "cases", Line: "cases", Summary: checked.Drawn},
	}
}

// markdownVersions are a run's versions of a saved task that declares nothing: one report whose case table holds the same rows.
func markdownVersions(id domain.TaskID) []domain.ResultVersion {
	table := "| Case | Result |\n|---|---|\n"
	for _, r := range standingRows(id) {
		table += "| " + r.Case + " | " + r.Result
		if r.Reason != "" {
			table += "<br>" + r.Reason
		}
		table += " |\n"
	}
	return []domain.ResultVersion{{Task: id, N: 1, Line: "fail: 1 of 4 cases", Summary: "# Checks\n\n" + table}}
}

// specParser reads every saved task document as spec, under the name and prompt the document gives.
type specParser struct {
	namedParser
	spec domain.TaskSpec
}

func (p specParser) Parse(text string) (domain.TaskSpec, error) {
	spec, err := p.namedParser.Parse(text)
	spec.Outputs, spec.Results = p.spec.Outputs, p.spec.Results
	return spec, err
}

// versionedRuns is runsOfSpec whose runs hold versions.
type versionedRuns struct {
	runsOfSpec
	versions func(id domain.TaskID) []domain.ResultVersion
}

func (r versionedRuns) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	return r.versions(id), nil
}

// savedPageOfSpec is savedPageRig whose saved task reads as spec.
func savedPageOfSpec(t *testing.T, spec domain.TaskSpec, tasks TaskReader) http.Handler {
	t.Helper()
	table := newTable()
	if w := asMia(newTaskRig(t, table), http.MethodPut, "/api/task-specs/checks", url.Values{"form": {"1"}, "base": {"0"}, "name": {"Checks"}, "prompt": {"Read the ticket first."}}); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	deps := savedTaskDeps()
	deps.Machines = noMachines{}
	deps.TaskSpecs = taskspec.New(table, specParser{spec: spec}, fixedClock{})
	deps.SpecForms = namedParser{}
	deps.Specs = tableSpecs{table}
	deps.Tasks = tasks
	srv, err := New(Config{UserHeader: "X-User"}, deps)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func ranChecks(id string) domain.Task {
	return domain.Task{ID: domain.TaskID(id), State: domain.Done, Spec: &domain.Spec{Name: "Checks"}, CreatedAt: sunday.Add(-time.Hour), EndedAt: sunday.Add(-time.Hour + 5*time.Minute)}
}

// The saved task page draws the cases of a run across its checks. A saved task that declares its outputs draws the rows
// of its check table; one that declares nothing draws those of its report's case table, as it always did.
func TestASavedTasksRunsShowTheCasesOfItsDeclaredCheckTable(t *testing.T) {
	spec := declaresCases(t)
	h := savedPageOfSpec(t, spec, versionedRuns{runsOfSpec: runsOfSpec{tasks: []domain.Task{ranChecks("12")}}, versions: func(id domain.TaskID) []domain.ResultVersion { return declaredVersions(t, spec, id) }})
	body := asMia(h, http.MethodGet, "/saved/checks", nil).Body.String()
	hasAll(t, body, "Cases across checks", `title="login: Pass"`, `title="export: Fail"`, `title="deploy: Blocked"`, `title="billing: Looks off"`)
}

func TestASavedTasksRunsStillShowTheCasesOfItsReportWhenItDeclaresNothing(t *testing.T) {
	h := savedPageOfSpec(t, declaresNothing(), versionedRuns{runsOfSpec: runsOfSpec{tasks: []domain.Task{ranChecks("12")}}, versions: markdownVersions})
	body := asMia(h, http.MethodGet, "/saved/checks", nil).Body.String()
	hasAll(t, body, "Cases across checks", `title="login: Pass"`, `title="export: Fail"`, `title="deploy: Blocked"`, `title="billing: Looks off"`)
}

// inboxTasks reads a task's versions as a store would.
type inboxTasks struct {
	linkTasks
	versions []domain.ResultVersion
}

func (i inboxTasks) Versions(context.Context, domain.TaskID) ([]domain.ResultVersion, error) {
	return i.versions, nil
}

// inboxRaised draws the entry of an ended task's detail in the inbox, which lists the rows a person must see.
func inboxRaised(t *testing.T, spec domain.TaskSpec, versions []domain.ResultVersion) string {
	t.Helper()
	s := &server{deps: Deps{
		Now: func() time.Time { return sunday }, Tasks: inboxTasks{versions: versions}, Results: wordsOnly{},
		TaskSpec: func(context.Context, domain.Task) (domain.TaskSpec, error) { return spec, nil },
	}}
	cards := []inboxCard{{Key: "task-12", TaskID: "12", RaisedLine: "1 Looks off · 1 Blocked"}}
	d := s.detailOf(context.Background(), cards, 0, nil)
	var b strings.Builder
	if err := inboxEvent(*d).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestTheInboxListsTheRaisedRowsOfADeclaredCheckTable(t *testing.T) {
	spec := declaresCases(t)
	body := inboxRaised(t, spec, declaredVersions(t, spec, "12"))
	hasAll(t, body, `<a class="mo-mono" href="/results/12/1#deploy">deploy</a>`, "Blocked", `<span class="mo-mono">billing</span>`, "Looks off")
	if strings.Contains(body, "export") {
		t.Errorf("a failed row is not one a person must see here: %s", body)
	}
}

// A declared row's note is the text of the columns after its check column, so a blocked row shows its reason.
func TestTheInboxShowsTheReasonOfABlockedRowOfADeclaredCheckTable(t *testing.T) {
	spec := declaresCases(t)
	body := inboxRaised(t, spec, declaredVersions(t, spec, "12"))
	hasAll(t, body, "waiting for the staging key")
}

func TestTheInboxStillListsTheRaisedRowsOfAReportWhenTheTaskDeclaresNothing(t *testing.T) {
	body := inboxRaised(t, declaresNothing(), markdownVersions("12"))
	hasAll(t, body, `<a class="mo-mono" href="/results/12/1#deploy">deploy</a>`, "Blocked", "waiting for the staging key", `<span class="mo-mono">billing</span>`, "Looks off")
	if strings.Contains(body, "export") {
		t.Errorf("a failed row is not one a person must see here: %s", body)
	}
}

// agreeingTries keeps Try 5: two runs of one case on the candidate arm.
type agreeingTries struct{ triesFake }

func (agreeingTries) LoadTry(_ context.Context, id domain.TryID) (domain.HomeTry, error) {
	if id != 5 {
		return domain.HomeTry{}, domain.ErrNotFound
	}
	return domain.HomeTry{
		TryStart: domain.TryStart{Spec: "audit", Cases: []string{"example-org/shop-web"}, N: 2, Change: domain.SpecVersions{Version: 3, Base: 2}},
		ID:       5, Tasks: []domain.TryTask{{Task: "11", Arm: domain.ArmCand, Case: "example-org/shop-web"}, {Task: "13", Arm: domain.ArmCand, Case: "example-org/shop-web"}},
	}, nil
}

// endedRuns holds the two ended runs of Try 5 and their versions.
type endedRuns struct {
	TaskReader
	versions func(id domain.TaskID) []domain.ResultVersion
}

func (endedRuns) Load(_ context.Context, id domain.TaskID) (domain.Task, error) {
	return domain.Task{ID: id, State: domain.Done, Repo: shopWeb, CreatedAt: sunday.Add(-time.Hour), EndedAt: sunday.Add(-time.Hour + 5*time.Minute)}, nil
}

func (e endedRuns) Versions(_ context.Context, id domain.TaskID) ([]domain.ResultVersion, error) {
	return e.versions(id), nil
}

// tryAgreement reads Try 5 as the person sees it and says how its two runs agree on their cases.
func tryAgreement(t *testing.T, spec domain.TaskSpec, versions func(id domain.TaskID) []domain.ResultVersion) string {
	t.Helper()
	s := &server{deps: Deps{
		Tasks: endedRuns{versions: versions}, HomeTries: agreeingTries{}, Results: noWords{},
		TaskSpec: func(context.Context, domain.Task) (domain.TaskSpec, error) { return spec, nil },
	}}
	try, err := s.deps.HomeTries.LoadTry(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.tryRows(context.Background(), try)
	if err != nil {
		t.Fatal(err)
	}
	agreements := domain.TryAgreements(rows)
	if len(agreements) != 1 {
		t.Fatalf("the Try compares %d groups of runs, want the one of the candidate on shop-web", len(agreements))
	}
	return agreements[0].Totals()
}

const agreeing = "3 of 4 cases agree in 2 runs · same cases selected: yes"

func TestATryComparesTheRunsOfADeclaredCheckTable(t *testing.T) {
	spec := declaresCases(t)
	if got := tryAgreement(t, spec, func(id domain.TaskID) []domain.ResultVersion { return declaredVersions(t, spec, id) }); got != agreeing {
		t.Errorf("got %q, want %q", got, agreeing)
	}
}

func TestATryStillComparesTheReportsOfRunsThatDeclareNothing(t *testing.T) {
	if got := tryAgreement(t, declaresNothing(), markdownVersions); got != agreeing {
		t.Errorf("got %q, want %q", got, agreeing)
	}
}
