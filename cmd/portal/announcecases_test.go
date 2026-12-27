package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
)

var caseWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Fail", Outcome: domain.OutcomeFail},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// caseRow is one case of a run, with the reason a blocked case gives.
type caseRow struct{ Case, Result, Reason string }

// sweepCases are the cases of a run of the sweep, and what each says to a channel: the fail and the look are told, the
// blocked case and the pass are not.
func sweepCases(export string) []caseRow {
	return []caseRow{{"login", "Pass", ""}, {"export", export, ""}, {"deploy", "Blocked", "waiting for the staging key"}, {"billing", "Looks off", ""}}
}

// declaredSweep is the sweep that publishes a report and a cases table, and takes its check from the table.
func declaredSweep(t *testing.T) domain.TaskSpec {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "result", Type: domain.ColumnChoice, Of: caseWords},
			{Name: "reason", Type: domain.ColumnText, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Blocked"}},
		}},
	}, "cases.result")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return domain.TaskSpec{Name: sweep.Name, Notify: sweep.Notify, Outputs: d}
}

// declaredRun gives task id the versions of a run of spec: its report, then the cases table moor drew from rows.
func (s *announceSetup) declaredRun(t *testing.T, spec domain.TaskSpec, task *domain.Task, rows []caseRow) {
	t.Helper()
	var data []map[string]string
	for _, r := range rows {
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
	s.reads.tasks = append(s.reads.tasks, *task)
	s.reads.versions[task.ID] = []domain.ResultVersion{
		{Task: task.ID, N: 1, Output: "report", Line: "act", Summary: "# Sweep\n\nTwo cases need you.\n"},
		{Task: task.ID, N: 2, Output: "cases", Line: "cases", Summary: checked.Drawn},
	}
}

// markdownRun gives task the one version of a run that declares nothing: a report whose case table holds rows.
func (s *announceSetup) markdownRun(task *domain.Task, rows []caseRow) {
	report := "| Case | Result |\n|---|---|\n"
	for _, r := range rows {
		report += "| " + r.Case + " | " + r.Result
		if r.Reason != "" {
			report += "<br>" + r.Reason
		}
		report += " |\n"
	}
	s.run(task, report)
}

// announcerOf is the announcer of the setup for tasks that run under spec.
func (s *announceSetup) announcerOf(spec domain.TaskSpec) *answer.Announcer {
	return answer.NewAnnouncer(answer.AnnounceDeps{
		Reads:   s.reads,
		Spec:    func(context.Context, domain.Task) (domain.TaskSpec, error) { return spec, nil },
		Channel: func(context.Context, domain.SettingsRepo) (string, error) { return s.channel, nil },
		Post: &slack.Client{API: s.slack.srv.URL + "/", HTTP: s.slack.srv.Client(), Token: func(context.Context) (string, error) {
			return s.token, nil
		}},
		PublicURL: "https://moor.example",
	})
}

// told reads the one message the channel got: its line and its table.
func told(t *testing.T, s *announceSetup) (string, [][]string) {
	t.Helper()
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts, want 1", len(posts))
	}
	return posts[0].section(), posts[0].table()
}

const toldLine = "*hkfc* · cve-sweep · 1 to fix, 1 to check · <https://moor.example/tasks/41|Open in moor>"

func TestADeclaredSweepTellsTheFailAndTheLookOfItsCheckTable(t *testing.T) {
	t.Parallel()
	s, spec := newAnnounceSetup(t), declaredSweep(t)
	task := sweepTask("41", 1, domain.Done)
	s.declaredRun(t, spec, &task, sweepCases("Fail"))
	if err := s.announcerOf(spec).Ended(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	line, table := told(t, s)
	want := [][]string{{"case", "result", "reason"}, {"export", "Fail", ""}, {"billing", "Looks off", ""}}
	if line != toldLine || !slices.EqualFunc(table, want, slices.Equal) {
		t.Errorf("told %q and table %q, want %q and %q", line, table, toldLine, want)
	}
}

func TestADeclaredSweepDoesNotTellACaseTheRunBeforeToldAgain(t *testing.T) {
	t.Parallel()
	s, spec := newAnnounceSetup(t), declaredSweep(t)
	before, task := sweepTask("40", 0, domain.Done), sweepTask("41", 1, domain.Done)
	s.declaredRun(t, spec, &before, []caseRow{{"export", "Fail", ""}})
	s.declaredRun(t, spec, &task, sweepCases("Fail"))
	if err := s.announcerOf(spec).Ended(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	posts := s.slack.got()
	if len(posts) != 1 {
		t.Fatalf("slack got %d posts, want 1", len(posts))
	}
	want := [][]string{{"case", "result", "reason"}, {"billing", "Looks off", ""}}
	if got := posts[0].table(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("table %q, want %q", got, want)
	}
}

// A failed run of a sweep that declares nothing but stands with a report tells the rows of the report, not its failure.
func TestAFailedSweepThatDeclaresNothingStillTellsTheRowsOfItsReport(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	spec := domain.TaskSpec{Name: sweep.Name, Notify: sweep.Notify, Results: caseWords}
	task := sweepTask("41", 1, domain.Failed)
	task.Failure = "the agent stopped"
	s.markdownRun(&task, sweepCases("Fail"))
	if err := s.announcerOf(spec).Ended(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	line, table := told(t, s)
	want := [][]string{{"Case", "Result"}, {"export", "Fail"}, {"billing", "Looks off"}}
	if line != toldLine || !slices.EqualFunc(table, want, slices.Equal) {
		t.Errorf("told %q and table %q, want %q and %q", line, table, toldLine, want)
	}
}

func TestASweepThatDeclaresNothingStillTellsTheRowsOfItsReport(t *testing.T) {
	t.Parallel()
	s := newAnnounceSetup(t)
	spec := domain.TaskSpec{Name: sweep.Name, Notify: sweep.Notify, Results: caseWords}
	task := sweepTask("41", 1, domain.Done)
	s.markdownRun(&task, sweepCases("Fail"))
	if err := s.announcerOf(spec).Ended(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	line, table := told(t, s)
	want := [][]string{{"Case", "Result"}, {"export", "Fail"}, {"billing", "Looks off"}}
	if line != toldLine || !slices.EqualFunc(table, want, slices.Equal) {
		t.Errorf("told %q and table %q, want %q and %q", line, table, toldLine, want)
	}
}
