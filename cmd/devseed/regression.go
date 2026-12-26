package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// regressionHead is what each version of the Regression check says before its outputs: who runs it, where and on what.
const regressionHead = `name: Regression check
repositories: [example-org/school-web]
boxes: 2
on:
  pull_request:
  workflow_dispatch:
permissions:
  forge:
    ".": [read, comment]
  hosts:
    - "*.preview.example-org.dev"
`

// regressionMarkdown is the Regression check as its first versions were: the agent writes the result tables in a markdown
// report, which moor reads back by the result words.
const regressionMarkdown = `results:
  Pass: pass
  Regression: fail
  Already failing: skip
  Looks off: look
  Blocked: blocked
prompt: |
  A pull request names a ticket, such as EX-142. Read the ticket for its expected results and number them.

  Open the preview build of the pull request, and main beside it. Walk each expected result with the steps a teacher or a student would take.

  Write the report as one line of facts, then a result table of the expected results, then a result table of regression tests from the project map.

  Never merge or approve.
review: Read your report back and check that every expected result has a row and a result.
`

// regressionCheck is the Regression check now: a report that includes the cases table moor checks row by row and reads
// the check from.
const regressionCheck = regressionHead + `outputs:
  report:
    type: page
  cases:
    type: table
    columns:
      Case: {type: text, unique: true}
      Expected: {type: text, required: true}
      Steps: {type: text}
      Before shot: {type: files}
      Before: {type: text}
      After shot: {type: files}
      After: {type: text}
      Result:
        type: choice
        of: {Pass: pass, Fail: fail, Regression: fail, Already failing: skip, Not tested: skip, Looks off: look, Undecided: look, Blocked: blocked}
      Note: {type: text, required_when: {Result: Blocked}}
check:
  from: cases.Result
prompt: |
  A pull request names a ticket, such as EX-142. Read the ticket for its expected results and number them.

  Open the preview build of the pull request, and main beside it. Walk each expected result with the steps a teacher or a student would take.

  Publish one folder: cases.json with a row for each expected result and each regression test from the project map, and index.md that includes it by the line ![[cases]].

  Never merge or approve.
review: Read your report back and check that every expected result has a row and a result.
`

// markdownCheck is a saved task that still has its agent write the result tables in markdown, so that way stays in view
// until it is retired.
const markdownCheck = `name: Markdown regression check
repositories: [example-org/school-web]
on:
  workflow_dispatch:
` + regressionMarkdown

var regressionWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Regression", Outcome: domain.OutcomeFail},
	{Word: "Already failing", Outcome: domain.OutcomeSkip},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// seedRegression saves the Regression check saved task with its versions, the last declaring its outputs, and the
// Markdown regression check, once.
func seedRegression(ctx context.Context, db *store.Store, now time.Time) error {
	const file = domain.SavedSpecDir + "regression-check.yaml"
	if _, err := db.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
		return err //nolint:wrapcheck // the store's own error, nil when the saved task is there
	}
	notes := []string{"First version", "One report form: a line, then tables", "Compare with main, not only the preview build", "Read the ticket for expected results", "Declare the outputs: a report that includes the cases table"}
	for i, note := range notes {
		text := regressionHead + regressionMarkdown
		if i == len(notes)-1 {
			text = regressionCheck
		}
		w := domain.TaskSpecWrite{File: file, Text: text, Note: note, Base: i, By: []domain.Person{"Ken", "Mia"}[i%2], At: now.Add(-time.Duration(len(notes)-i) * 36 * time.Hour)}
		if _, err := db.SaveTaskSpec(ctx, w); err != nil {
			return fmt.Errorf("regression check version %d: %w", i+1, err)
		}
	}
	w := domain.TaskSpecWrite{File: domain.SavedSpecDir + "markdown-regression-check.yaml", Text: markdownCheck, Note: "seeded", By: "Ken", At: now.Add(-20 * 24 * time.Hour)}
	if _, err := db.SaveTaskSpec(ctx, w); err != nil {
		return fmt.Errorf("markdown regression check: %w", err)
	}
	return nil
}

func pullContext(number int, title, sha string) string {
	return fmt.Sprintf(`{"action":"synchronize","number":%[1]d,"repository":{"full_name":"example-org/school-web"},"pull_request":{"number":%[1]d,"title":%[2]q,"html_url":"https://github.com/example-org/school-web/pull/%[1]d","state":"open","head":{"sha":%[3]q,"ref":"b"},"base":{"ref":"main"},"user":{"login":"dana"}},"sender":{"login":"dana"}}`, number, title, sha)
}

// casesReport is a report with one table of expected results and one of regression tests.
func casesReport(expected, regression [][2]string) string {
	table := func(heading string, rows [][2]string) string {
		out := "## " + heading + "\n\n| Case | Result |\n|---|---|\n"
		for _, r := range rows {
			out += "| " + r[0] + " | " + r[1] + " |\n"
		}
		return out + "\n"
	}
	return "# Regression check\n\n" + table("Expected results", expected) + table("Regression tests", regression)
}

func publishedCases(line, report string) func(context.Context, *staged) error {
	return func(ctx context.Context, s *staged) error {
		s.wait(4 * time.Minute)
		s.version++
		_, err := s.svc.Publish(ctx, s.id, task.PublishInput{Line: line, Summary: report, Report: true, EntryURL: s.resultURL, Digest: "v" + strconv.Itoa(s.version) + "-" + string(s.id), Words: regressionWords})
		return wrap("publish", err)
	}
}

func regressionRun(number int, title, commit string, ago time.Duration, line string, rows []caseRow) scene {
	return scene{
		spec: "Regression check", source: "github", repo: "example-org/school-web", by: "Dana", ago: ago, setUp: true, version: 5,
		group: "example-org/school-web#" + strconv.Itoa(number), commit: commit, context: pullContext(number, title, commit),
		then: steps(publishedCheck(line, commit[:8], rows), commented),
	}
}

// regressionScenes are the Regression check's runs on two pull requests, each a report that includes its cases table:
// three checks of one, a blocked one of the other, and one Mia started by hand with rows to look at.
var regressionScenes = []scene{
	regressionRun(54, "Marks export as CSV", "b71f20cd3a11", 14*24*time.Hour, "1 Blocked", []caseRow{
		passed("131-A", "The marks export downloads as CSV.", "1. Open Marks\n2. Choose Export as CSV"),
		{Case: "131-B", Expected: "The CSV holds one row a student.", Steps: "1. Open Marks\n2. Export a class", Result: "Blocked", Note: "Needs: a school with marks in it\nWhat was tried: the demo school, which has no marks"},
		passed("R-1", "Sign-in still works.", "1. Sign in as a teacher"),
		passed("R-2", "The class list still loads.", "1. Open Classes"),
	}),
	regressionRun(57, "Late submissions show a banner", "c2e81b4aa001", 5*time.Hour, "1 Regression", lateRows("Regression", "Pass")),
	regressionRun(57, "Late submissions show a banner", "e90a3d7b2c02", 3*time.Hour, "1 Looks off", lateRows("Pass", "Looks off")),
	regressionRun(57, "Late submissions show a banner", "4d7c9e15f003", 50*time.Minute, "All passed", lateRows("Pass", "Pass")),
	{
		spec: "Regression check", source: "run", repo: "example-org/school-web", by: "Mia", ago: 70 * time.Minute, setUp: true, version: 5, commit: "9a1c44e0b7d2",
		then: steps(publishedCheck("1 Looks off, 1 Blocked", "9a1c44e0", []caseRow{
			passed("142-A", "A teacher sees the late badge on a submission.", "1. Open Assignments\n2. Open a late submission"),
			{Case: "142-B", Expected: "The badge reads Late by 2 days.", Steps: "1. Open a submission two days late", BeforeShot: true, Before: "No badge", AfterShot: true, Film: true, After: "The badge reads Late", Result: "Looks off", Note: "The badge drops the number of days"},
			{Case: "142-C", Expected: "A parent is told by email.", Steps: "1. Submit late as a student\n2. Read the parent's mail", Result: "Blocked", Note: "Needs: a mail sink on the preview build\nWhat was tried: the preview has no outgoing mail"},
		})),
	},
}

// lateRows are the rows of a check of the late banner, its first case and its second giving the words.
func lateRows(first, second string) []caseRow {
	a := passed("139-A", "A late submission shows a red banner.", "1. Open Assignments\n2. Open a late submission")
	a.Result, a.Film = first, true
	if first != "Pass" {
		a.After, a.Note = "No banner", "The banner is gone since this build"
	}
	b := passed("139-B", "The banner names the due date.", "1. Open a late submission")
	b.Result = second
	if second == "Looks off" {
		b.Note = "The date shows in the American order"
	}
	return []caseRow{
		a, b, passed("139-C", "An on-time submission shows no banner.", "1. Open an on-time submission"),
		passed("R-1", "Sign-in still works.", "1. Sign in as a teacher"),
		{Case: "R-3", Expected: "The gradebook prints.", Steps: "1. Open the gradebook\n2. Print", Result: "Already failing", Note: "Fails on main too"},
	}
}

// markdownScenes are runs of the Markdown regression check, which still writes its tables in the report.
var markdownScenes = []scene{{
	spec: "Markdown regression check", source: "run", repo: "example-org/school-web", by: "Ken", ago: 6 * 24 * time.Hour, setUp: true, version: 1,
	then: steps(publishedCases("1 Regression", casesReport(
		[][2]string{{"139-A", "Regression"}, {"139-B", "Pass"}}, [][2]string{{"R-1", "Pass"}, {"R-3", "Already failing"}}))),
}}
