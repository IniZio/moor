package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const caseHead = "| Case | Steps | Before | After | Result |\n|---|---|---|---|---|\n"

func TestACaseTableIsReadByItsCaseAndResultColumnsUnderItsNearestHeading(t *testing.T) {
	doc := "# Report\n\n## Web\n\n" + caseHead +
		"| `web-home` | 1. Open | ![a](a.png) | ![b](b.png) | ✅ Pass |\n" +
		"| [web-cart](#web-cart) | 1. Add | n/a | seen | ❌ **Regression** |\n\n" +
		"## API\n\n| Case | Result |\n|---|---|\n| api-list | Same |\n"
	want := []domain.CaseRow{
		{Case: "web-home", Result: "Pass", Group: "Web"},
		{Case: "web-cart", Result: "Regression", Group: "Web"},
		{Case: "api-list", Result: "Same", Group: "API"},
	}
	if got := domain.CaseRows(doc); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestATableNotShapedAsACaseTableIsAnOrdinaryTable(t *testing.T) {
	for _, doc := range []string{
		"| Flow | Result |\n| --- | --- |\n| Checkout | whatever |\n",
		"| Case | Notes |\n| --- | --- |\n| a | b |\n",
		"| # | Case | Result |\n|---|---|---|\n| 1 | a | nonsense |\n",
		"```\n| Case | Result |\n|---|---|\n| a | nonsense |\n```\n",
		"No table at all.",
	} {
		if rows := domain.CaseRows(doc); len(rows) != 0 {
			t.Errorf("%q: read %+v", doc, rows)
		}
		if _, err := domain.CleanReport(doc); err != nil {
			t.Errorf("%q: refused: %v", doc, err)
		}
		if got := domain.CountCases(doc); got != doc {
			t.Errorf("%q: counted as %q", doc, got)
		}
	}
}

// refusal publishes doc as a report and gives the refusal's text, failing the test when it is not ErrCaseTable.
func refusal(t *testing.T, doc string) string {
	t.Helper()
	_, err := domain.CleanReport(doc)
	if !errors.Is(err, domain.ErrCaseTable) {
		t.Fatalf("CleanReport(%q) = %v, want ErrCaseTable", doc, err)
	}
	if !strings.HasSuffix(err.Error(), "Fix the report and publish again") {
		t.Errorf("the refusal does not say how to go on: %q", err)
	}
	return err.Error()
}

func wantSaid(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(got, p) {
			t.Errorf("refusal %q does not say %q", got, p)
		}
	}
}

func TestAnUnknownResultWordIsRefusedNamingTheRowAndTheWords(t *testing.T) {
	got := refusal(t, "## Web\n\n"+caseHead+"| web-home | 1 | a | b | Pass |\n| web-cart | 1 | a | b | Passed<br>mostly |\n")
	wantSaid(t, got, "case `web-cart` (row 2 of the case table under \"Web\")", `"Passed<br>mostly"`,
		"write one of Pass, Same, Upgraded, Shown, Added, Changed, Fail, Regression, Vulnerable, Blocked, Skipped, Dropped")
	if strings.Contains(got, "web-home") {
		t.Errorf("a good row is named: %q", got)
	}
}

func TestACaseIdTwiceInTheDocumentIsRefused(t *testing.T) {
	got := refusal(t, "## Web\n\n| Case | Result |\n|---|---|\n| a | Pass |\n\n## API\n\n| Case | Result |\n|---|---|\n| a | Fail |\n")
	wantSaid(t, got, "case `a` is in row 1 of the case table under \"Web\" and again in row 1 of the case table under \"API\"", "give each case its own id")
}

func TestABlockedRowNeedsAHeadingThatIsExactlyItsCaseId(t *testing.T) {
	table := "| Case | Result |\n|---|---|\n| 142-C | ⚠️ **Blocked** |\n"
	got := refusal(t, table+"\n## 142-C needs\n\nA graded exam.\n")
	wantSaid(t, got, "case `142-C` is Blocked, but no heading reads exactly `142-C`", "add a section headed `## 142-C` that says what would unblock it")
	for _, ok := range []string{table + "\n## 142-C\n\nNeeds a graded exam.\n", table + "\n### `142-C`\n\nNeeds a graded exam.\n"} {
		if _, err := domain.CleanReport(ok); err != nil {
			t.Errorf("%q: refused: %v", ok, err)
		}
	}
}

func TestACaseTableOfOneColumnIsRefused(t *testing.T) {
	for _, doc := range []string{"| Case |\n|---|\n| a |\n", "# Runs\n\n| Result |\n|---|\n| Pass |\n"} {
		wantSaid(t, refusal(t, doc), "has one column: a case table starts with a Case column and ends with a Result column")
	}
}

func TestARowWithNoCaseIdIsRefused(t *testing.T) {
	wantSaid(t, refusal(t, "| Case | Result |\n|---|---|\n|  | Pass |\n"), "row 1 of the case table above the first heading has no case id")
}

func TestEveryProblemIsNamedInOneRefusal(t *testing.T) {
	got := refusal(t, "| Case | Result |\n|---|---|\n| a | Nope |\n| a | Blocked |\n")
	wantSaid(t, got, `"Nope"`, "is in row 1", "is Blocked")
}

func TestASummaryIsRefusedInTheWordsOfASummary(t *testing.T) {
	_, err := domain.CleanSummary("| Case | Result |\n|---|---|\n| a | Nope |\n")
	if !errors.Is(err, domain.ErrCaseTable) || !strings.HasPrefix(err.Error(), "the summary's case tables are wrong: ") {
		t.Errorf("got %v", err)
	}
}

func TestCountsGoUnderTheTitleAndUnderEachGroupWhenThereAreSeveral(t *testing.T) {
	doc := "# Report\n\n## Web\n" + "| Case | Result |\n|---|---|\n| a | Pass |\n| b | Fail |\n\n" +
		"## API\n\n| Case | Result |\n|---|---|\n| c | Pass |\n"
	want := "# Report\n\n3 cases · 2 Pass · 1 Fail\n\n\n## Web\n\n2 cases · 1 Pass · 1 Fail\n\n" +
		"| Case | Result |\n|---|---|\n| a | Pass |\n| b | Fail |\n\n## API\n\n1 case · 1 Pass\n\n\n| Case | Result |\n|---|---|\n| c | Pass |\n"
	if got := domain.CountCases(doc); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := domain.CaseRows(domain.CountCases(doc)); len(got) != 3 {
		t.Errorf("the counted report reads %+v", got)
	}
}

func TestOneGroupGetsOnlyTheTopCountsLine(t *testing.T) {
	doc := "## Web\n\n| Case | Result |\n|---|---|\n| a | Blocked |\n\n## a\n\nNeeds a seed.\n"
	if got, want := domain.CountCases(doc), "1 case · 1 Blocked\n\n"+doc; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
