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

const regressionCheck = `name: Regression check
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
results:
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

var regressionWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Regression", Outcome: domain.OutcomeFail},
	{Word: "Already failing", Outcome: domain.OutcomeSkip},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// seedRegression saves the Regression check saved task with its versions, once.
func seedRegression(ctx context.Context, db *store.Store, now time.Time) error {
	const file = domain.SavedSpecDir + "regression-check.yaml"
	if _, err := db.LatestTaskSpec(ctx, file); !errors.Is(err, domain.ErrNotFound) {
		return err //nolint:wrapcheck // the store's own error, nil when the saved task is there
	}
	notes := []string{"First version", "One report form: a line, then tables", "Compare with main, not only the preview build", "Read the ticket for expected results", "Record a video for failing cases"}
	for i, note := range notes {
		w := domain.TaskSpecWrite{File: file, Text: regressionCheck, Note: note, Base: i, By: []domain.Person{"Ken", "Mia"}[i%2], At: now.Add(-time.Duration(len(notes)-i) * 36 * time.Hour)}
		if _, err := db.SaveTaskSpec(ctx, w); err != nil {
			return fmt.Errorf("regression check version %d: %w", i+1, err)
		}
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

func regressionRun(number int, title, commit string, ago time.Duration, line, report string) scene {
	return scene{
		spec: "Regression check", source: "github", repo: "example-org/school-web", by: "Dana", ago: ago, setUp: true, version: 5,
		group: "example-org/school-web#" + strconv.Itoa(number), commit: commit, context: pullContext(number, title, commit),
		then: steps(publishedCases(line, report), commented),
	}
}

func pass(ids ...string) [][2]string {
	var rows [][2]string
	for _, id := range ids {
		rows = append(rows, [2]string{id, "Pass"})
	}
	return rows
}

// regressionScenes are the Regression check's runs on two pull requests: three checks of one, a blocked one of the other.
var regressionScenes = []scene{
	regressionRun(54, "Marks export as CSV", "b71f20cd3a11", 14*24*time.Hour, "1 Blocked", casesReport(
		append(pass("131-A"), [2]string{"131-B", "Blocked"}), pass("R-1", "R-2"))+"## 131-B\n\nThe export needs a school with marks in it.\n"),
	regressionRun(57, "Late submissions show a banner", "c2e81b4aa001", 5*time.Hour, "1 Regression", casesReport(
		[][2]string{{"139-A", "Regression"}, {"139-B", "Pass"}, {"139-C", "Pass"}}, append(pass("R-1", "R-2"), [2]string{"R-3", "Already failing"}))),
	regressionRun(57, "Late submissions show a banner", "e90a3d7b2c02", 3*time.Hour, "1 Looks off", casesReport(
		[][2]string{{"139-A", "Pass"}, {"139-B", "Looks off"}, {"139-C", "Pass"}}, append(pass("R-1", "R-2"), [2]string{"R-3", "Already failing"}))),
	regressionRun(57, "Late submissions show a banner", "4d7c9e15f003", 50*time.Minute, "All passed", casesReport(
		[][2]string{{"139-A", "Pass"}, {"139-B", "Pass"}, {"139-C", "Pass"}, {"139-D", "Pass"}}, append(pass("R-1", "R-2"), [2]string{"R-3", "Already failing"}))),
}
