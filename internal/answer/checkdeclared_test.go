package answer_test

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

var casesWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Fail", Outcome: domain.OutcomeFail},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// reportAndCases is the outputs block of the section 3 spec: a report page and a cases table whose result column is the check.
func reportAndCases(t *testing.T) domain.Declared {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "result", Type: domain.ColumnChoice, Of: casesWords},
		}},
	}, "cases.result")
	if len(errs) > 0 {
		t.Fatalf("the declaration is good: %v", errs)
	}
	return d
}

// specRig is a check rig whose tasks run under spec, with a blob store for the tables they publish.
type specRig struct {
	*checkRig
	blobs heldBlobs
}

func newSpecRig(t *testing.T, spec domain.TaskSpec) *specRig {
	t.Helper()
	cr := newCheckRig(t)
	blobs := heldBlobs{}
	clock := tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))
	cr.tasks = task.New(cr.mem, clock, task.Config{Answerable: map[domain.EventSource]bool{"forge": true}, Blobs: blobs})
	cr.svc = answer.New(answer.Deps{
		Tasks: cr.tasks, Reads: cr.mem, Deliveries: cr.rows, Posters: map[domain.EventSource]answer.Poster{"forge": cr.poster},
		Checkers: map[domain.EventSource]answer.Checker{"forge": cr.checks}, PublicURL: "https://portal.example.test", Clock: clock, Blobs: blobs,
		TaskSpec: func(context.Context, domain.Task) (domain.TaskSpec, error) { return spec, nil },
	})
	cr.tasks.NotifyMoved(func(ctx context.Context, tk domain.Task, from domain.State) { _ = cr.svc.Moved(ctx, tk, from) })
	return &specRig{checkRig: cr, blobs: blobs}
}

func (r *specRig) report(id domain.TaskID, line string) {
	r.t.Helper()
	in := task.PublishInput{Output: "report", Line: line, EntryURL: "https://results.example/report", Digest: "report-" + line, Page: []byte("<p>report</p>")}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		r.t.Fatal(err)
	}
}

// cases publishes data as cases.json, the way a table is published.
func (r *specRig) cases(id domain.TaskID, data string) {
	r.t.Helper()
	sum := domain.BlobSum(sha256.Sum256([]byte(data)))
	r.blobs[domain.ResultBlobKey(id, sum)] = []byte(data)
	m := &domain.ResultManifest{Entry: "cases.json", Files: []domain.ResultFile{{Path: "cases.json", Size: int64(len(data)), Sum: sum, ContentType: "application/json"}}}
	in := task.PublishInput{Output: "cases", Line: "cases", EntryURL: "https://results.example/cases", Digest: "cases-" + data, Manifest: m}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		r.t.Fatal(err)
	}
}

func TestCheckFollowsCheckFrom(t *testing.T) {
	r := newSpecRig(t, domain.TaskSpec{Outputs: reportAndCases(t)})
	id := r.queued("evidence", "")
	r.start(id)

	r.report(id, "pass: all good")
	got := r.checks.only(t).check
	if !got.Finished || got.Conclusion != domain.CheckSuccess || got.Title != "all good" || got.ResultURL != "https://results.example/report" {
		t.Errorf("before the cases: check %+v, want success from the line of the report", got)
	}

	r.cases(id, `[{"case":"login","result":"Pass"},{"case":"export","result":"Fail"}]`)
	got = r.checks.only(t).check
	if got.Conclusion != domain.CheckFailure || got.ResultURL != "https://results.example/report" {
		t.Errorf("after a failing case: check %+v, want failure, still on the report's page", got)
	}

	r.cases(id, `[{"case":"login","result":"Pass"},{"case":"export","result":"Pass"}]`)
	got = r.checks.only(t).check
	if got.Conclusion != domain.CheckSuccess || got.ResultURL != "https://results.example/report" {
		t.Errorf("after the newer cases pass: check %+v, want success, still on the report's page", got)
	}
}

func TestADeclaredCheckDoesNotReadAMarkdownCaseTable(t *testing.T) {
	r := newSpecRig(t, domain.TaskSpec{Outputs: reportAndCases(t)})
	id := r.queued("evidence", "")
	r.start(id)
	in := task.PublishInput{
		Output: "report", Line: "pass: all good", EntryURL: "https://results.example/report", Digest: "d1", Page: []byte("<p>r</p>"),
		Summary: "| Case | Result |\n| --- | --- |\n| a | Fail |\n",
	}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		t.Fatal(err)
	}
	if got := r.checks.only(t).check; got.Conclusion != domain.CheckSuccess {
		t.Errorf("check %+v, want the line of the report, since the cases come from the declared table", got)
	}
}

func TestAResultsTaskCheckStillReadsItsMarkdownCaseTable(t *testing.T) {
	words := domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "Regression", Outcome: domain.OutcomeFail}}
	r := newSpecRig(t, domain.TaskSpec{Results: words})
	id := r.queued("evidence", "")
	r.start(id)
	in := task.PublishInput{
		Line: "pass: 1 of 2", EntryURL: "https://results.example/d1", Digest: "d1", Report: true,
		Summary: "| Case | Result |\n| --- | --- |\n| a | Pass |\n| b | Regression |\n",
	}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		t.Fatal(err)
	}
	if got := r.checks.only(t).check; got.Conclusion != domain.CheckFailure || got.ResultURL != "https://results.example/d1" {
		t.Errorf("check %+v, want failure from the Regression row", got)
	}
}

func TestTheServiceGivesTheWordsAndRulesOfTheTasksSpec(t *testing.T) {
	declared := newSpecRig(t, domain.TaskSpec{Outputs: reportAndCases(t)})
	id := declared.running("evidence")
	words, err := declared.svc.ResultWords(context.Background(), id)
	if err != nil || words.List() != "Pass, Looks off, Fail, Blocked" {
		t.Errorf("words %v, %v, want the words of the check column", words.List(), err)
	}
	rules, err := declared.svc.PublishRules(context.Background(), id)
	if err != nil || !strings.Contains(rules, "report") || !strings.Contains(rules, "cases") || strings.Contains(rules, "case table") {
		t.Errorf("rules of a declared task: %q, %v", rules, err)
	}

	custom := domain.ResultWords{{Word: "Fine", Outcome: domain.OutcomePass}, {Word: "Bad", Outcome: domain.OutcomeFail}}
	own := newSpecRig(t, domain.TaskSpec{Results: custom})
	id = own.running("evidence")
	words, err = own.svc.ResultWords(context.Background(), id)
	if err != nil || words.List() != "Fine, Bad" {
		t.Errorf("words %v, %v, want the spec's results", words.List(), err)
	}
	rules, err = own.svc.PublishRules(context.Background(), id)
	if err != nil || rules != domain.CaseTableRules(custom) {
		t.Errorf("rules of a results task: %q, %v, want the case table rules of its words", rules, err)
	}

	plain := newRig(t)
	id = plain.running("evidence")
	words, err = plain.svc.ResultWords(context.Background(), id)
	if err != nil || words.List() != domain.DefaultResultWords.List() {
		t.Errorf("words %v, %v, want the defaults when no spec hook is wired", words.List(), err)
	}
}
