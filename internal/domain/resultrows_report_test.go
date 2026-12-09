package domain_test

import (
	"embed"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The two reports are the Regression check's one-document report, as an invented product shows it: one with a
// "#" table and a regression table, one whose folded table repeats the header.
//
//go:embed testdata/report-*.md
var reports embed.FS

func report(t *testing.T, name string) string {
	t.Helper()
	b, err := reports.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func named(rows []domain.ResultRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Case+" = "+r.Result)
	}
	return out
}

func TestTheRowsOfAReportAreNamedByTheirIdOrAreaAndTestAndGiveOneResultWord(t *testing.T) {
	cases := []struct {
		file string
		want []string
	}{
		{"report-regression.md", []string{
			"142-A = regression", "142-B = passed", "142-C = blocked",
			"Grading · A mark updates the total = passed",
			"Grading · The paper opens on the marking screen = passed",
			"Submissions · The list shows every submission of a mock exam = passed",
			"My exams · A student opens a graded paper = passed",
		}},
		{"report-folds.md", []string{
			"57-A = passed", "57-B = passed", "57-C = failed",
			"Checkout · A customer pays for the cart = blocked",
			"Wish list · A signed-out visitor is asked to sign in before saving (new) = failed",
			"Products · The product page shows price and stock = passed",
			"Cart · A product added to the cart shows in it = passed",
			"Account · A customer signs in = passed",
			"Search · A search finds a product by name = passed",
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			rows := domain.ResultRows(report(t, c.file))
			for _, line := range named(rows) {
				t.Log(line)
			}
			if got := named(rows); !slices.Equal(got, c.want) {
				t.Errorf("rows = %q, want %q", got, c.want)
			}
		})
	}
}

func TestABlockedRowOfAReportKeepsTheTextAfterItsLineBreakAsWhatHappened(t *testing.T) {
	rows := domain.ResultRows(report(t, "report-regression.md"))
	want := domain.ResultRow{Result: "blocked", Case: "142-C", What: "Needs: one graded mock exam in the test data", Report: true}
	if got := rows[2]; got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
}

func TestAResultCellGivesItsWordWithNoEmojiBoldOrTextAfterTheLineBreak(t *testing.T) {
	cases := map[string]string{
		"✅ Pass":                          "passed",
		"❌ **Fail**":                      "failed",
		"❌ **Regression**":                "regression",
		"⚠️ **Already failing**":          "already failing",
		"⚠️ **Blocked**<br>Needs: a key":  "blocked",
		"⚠️ **Blocked**<br/>Needs: a key": "blocked",
		"✅ Same":                          "passed",
		"✅ Same, plus the new tool":       "passed",
		"✅ Same, plus a <br> not a break": "passed",
		"Sameness":                        "sameness",
		"failed (base unknown)":           "failed (base unknown)",
	}
	for cell, want := range cases {
		in := "| # | Result |\n|---|---|\n| a | " + cell + " |"
		rows := domain.ResultRows(in)
		if len(rows) != 1 || rows[0].Result != want {
			t.Errorf("%q: rows = %+v, want the word %q", cell, rows, want)
		}
	}
}

func TestATableWithNoResultCellOrNoNameCellIsNoResultsTable(t *testing.T) {
	for _, in := range []string{
		"| # | Expected |\n|---|---|\n| a | blocked |",
		"| Result | Count |\n|---|---|\n| blocked | 3 |",
		"| # | Result |\n| a | blocked |",
		"| # | Result | Extra |\n|---|---|\n| a | blocked | x |",
	} {
		if rows := domain.ResultRows(in); rows != nil {
			t.Errorf("%q gave rows %+v", in, rows)
		}
	}
}

func TestAReportWhoseBlockedRowsSayWhatTheyNeedIsKept(t *testing.T) {
	for _, file := range []string{"report-regression.md", "report-folds.md"} {
		if _, err := domain.CleanReport(report(t, file)); err != nil {
			t.Errorf("%s: CleanReport refused it: %v", file, err)
		}
	}
}

func TestABlockedRowOfAReportWithNoNeedsTextIsRefusedWithTheRow(t *testing.T) {
	const needsCell = "<br>Needs: one graded mock exam in the test data"
	for name, cell := range map[string]string{"no needs": "", "needs with no text": "<br>Needs:", "needs only after the break": "<br>Needs: "} {
		t.Run(name, func(t *testing.T) {
			in := strings.Replace(report(t, "report-regression.md"), needsCell, cell, 1)
			_, err := domain.CleanReport(in)
			const want = "a blocked row must say what was tried, what went wrong and what is needed: row `142-C` has no `Needs:` text"
			if !errors.Is(err, domain.ErrSummaryBlocked) || !errors.Is(err, domain.ErrBlockedNoNeeds) || errors.Is(err, domain.ErrBlockedNoCommand) || err.Error() != want {
				t.Errorf("got %v, want %q", err, want)
			}
		})
	}
}

func TestABlockedRowOfAReportIsNamedByAreaAndTestWhenItHasNoId(t *testing.T) {
	in := strings.Replace(report(t, "report-folds.md"), "<br>Needs: a test card account for the payment service", "", 1)
	_, err := domain.CleanReport(in)
	if err == nil || !strings.Contains(err.Error(), "row `Checkout · A customer pays for the cart` has no `Needs:` text") {
		t.Errorf("got %v", err)
	}
}

// Two runs of one pull request word the same cases differently, yet every row has the same name and result word.
func TestTwoRunsOfOneReportAgreeOnEveryRowWhateverTheirPlusTextSays(t *testing.T) {
	first := report(t, "report-folds.md")
	second := strings.NewReplacer(
		"✅ Same, plus the new button", "✅ Same, plus a heart on the button",
		"Steel kettle, $39, expected $39", "Steel kettle, $39",
		"❌ **Fail**", "❌ **Fail**",
	).Replace(first)
	if first == second {
		t.Fatal("the second run is no different")
	}
	run := func(task, md string) domain.TryRow {
		return domain.TryRow{TryTask: domain.TryTask{Task: domain.TaskID(task), Arm: domain.ArmCand, Case: "pr-1"}, Results: domain.ResultRows(md)}
	}
	got := domain.TryAgreements([]domain.TryRow{run("1", first), run("2", second)})
	if len(got) != 1 || got[0].Agree != 9 || got[0].Cases != 9 || !got[0].SameCases || len(got[0].Differ) != 0 {
		t.Errorf("agreement = %+v", got)
	}
}
