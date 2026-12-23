package domain_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const caseHead = "| Case | Steps | Before | After | Result |\n|---|---|---|---|---|\n"

// regressionWords are the words of the Regression check's spec.
var regressionWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Regression", Outcome: domain.OutcomeFail},
	{Word: "Already failing", Outcome: domain.OutcomeSkip},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Needs data", Outcome: domain.OutcomeBlocked},
}

func TestACaseTableIsReadByItsCaseAndResultColumnsUnderItsNearestHeading(t *testing.T) {
	doc := "# Report\n\n## Web\n\n" + caseHead +
		"| `web-home` | 1. Open | ![a](a.png) | ![b](b.png) | ✅ Pass |\n" +
		"| [web-cart](#web-cart) | 1. Add | n/a | seen | ❌ **Regression** |\n\n" +
		"## API\n\n| Case | Result |\n|---|---|\n| api-list | already FAILING |\n"
	want := []domain.CaseRow{
		{Case: "web-home", Result: "Pass", Outcome: domain.OutcomePass, Group: "Web"},
		{Case: "web-cart", Result: "Regression", Outcome: domain.OutcomeFail, Group: "Web"},
		{Case: "api-list", Result: "Already failing", Outcome: domain.OutcomeSkip, Group: "API"},
	}
	if got := domain.CaseRows(doc, regressionWords); !reflect.DeepEqual(got, want) {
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
		if rows := domain.CaseRows(doc, nil); len(rows) != 0 {
			t.Errorf("%q: read %+v", doc, rows)
		}
		if err := domain.CheckCases(doc, "report", nil); err != nil {
			t.Errorf("%q: refused: %v", doc, err)
		}
		if got := domain.CountCases(doc, nil); got != doc {
			t.Errorf("%q: counted as %q", doc, got)
		}
	}
}

// refusal checks doc as a report of a task with words and gives the refusal's text, failing the test when it is not
// ErrCaseTable.
func refusal(t *testing.T, doc string, words domain.ResultWords) string {
	t.Helper()
	err := domain.CheckCases(doc, "report", words)
	if !errors.Is(err, domain.ErrCaseTable) {
		t.Fatalf("CheckCases(%q) = %v, want ErrCaseTable", doc, err)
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

func TestAWordTheTaskDidNotListIsRefusedNamingTheRowAndTheTasksWords(t *testing.T) {
	got := refusal(t, "## Web\n\n"+caseHead+"| web-home | 1 | a | b | Pass |\n| web-cart | 1 | a | b | Fail<br>mostly |\n", regressionWords)
	wantSaid(t, got, "case `web-cart` (row 2 of the case table under \"Web\")", `"Fail"`,
		"not one of this task's result words: write one of Pass, Regression, Already failing, Looks off, Needs data")
	if strings.Contains(got, "web-home") {
		t.Errorf("a good row is named: %q", got)
	}
}

func TestAResultCellMayCarryANoteAfterItsWord(t *testing.T) {
	for _, br := range []string{"<br>", "<br/>", "<br />"} {
		doc := "## Web\n\n" + caseHead + "| web-home | 1 | a | b | ✅ **Pass**" + br + "Same before: no proof of the change |\n"
		if err := domain.CheckCases(doc, "report", regressionWords); err != nil {
			t.Errorf("a word with a note after %q is refused: %v", br, err)
		}
		rows := domain.CaseRows(doc, regressionWords)
		if len(rows) != 1 || rows[0].Result != "Pass" || rows[0].Outcome != domain.OutcomePass {
			t.Errorf("rows after %q = %+v, want one Pass row", br, rows)
		}
	}
}

func TestAnUnlistedWordBeforeANoteIsRefusedQuotingOnlyTheWord(t *testing.T) {
	got := refusal(t, "## Web\n\n"+caseHead+"| web-cart | 1 | a | b | Fail<br>Pass in the note does not help |\n", regressionWords)
	wantSaid(t, got, "case `web-cart`", `"Fail"`, "not one of this task's result words")
	if strings.Contains(got, "note") {
		t.Errorf("the refusal quotes the note: %q", got)
	}
}

func TestATaskThatListsNoWordsTakesTheDefaults(t *testing.T) {
	doc := "# Report\n\n| Case | Result |\n|---|---|\n| a | Pass |\n| b | Fail |\n| c | Looks off |\n| d | Skipped |\n| e | Blocked |\n\n## e\n\nNeeds a seed.\n"
	if err := domain.CheckCases(doc, "report", nil); err != nil {
		t.Fatalf("the default words are refused: %v", err)
	}
	if got := domain.CountCases(doc, nil); !strings.HasPrefix(got, "# Report\n\n5 cases · 1 Pass · 1 Fail · 1 Looks off · 1 Blocked · 1 Skipped\n") {
		t.Errorf("counted as %q", got)
	}
	wantSaid(t, refusal(t, "| Case | Result |\n|---|---|\n| a | Regression |\n", nil), "write one of Pass, Fail, Looks off, Blocked, Skipped")
}

func TestTheCountsLineNamesTheTasksOwnWordsInItsOrder(t *testing.T) {
	doc := "| Case | Result |\n|---|---|\n| a | Already failing |\n| b | Pass |\n| c | Regression |\n| d | Pass |\n"
	if got, want := domain.CountCases(doc, regressionWords), "4 cases · 2 Pass · 1 Regression · 1 Already failing\n\n"+doc; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACaseIdTwiceInTheDocumentIsRefused(t *testing.T) {
	got := refusal(t, "## Web\n\n| Case | Result |\n|---|---|\n| a | Pass |\n\n## API\n\n| Case | Result |\n|---|---|\n| a | Fail |\n", nil)
	wantSaid(t, got, "case `a` is in row 1 of the case table under \"Web\" and again in row 1 of the case table under \"API\"", "give each case its own id")
}

func TestARowOfTheBlockedOutcomeNeedsAHeadingThatIsExactlyItsCaseId(t *testing.T) {
	table := "| Case | Result |\n|---|---|\n| 142-C | ⚠️ **Needs data** |\n"
	got := refusal(t, table+"\n## 142-C needs\n\nA graded exam.\n", regressionWords)
	wantSaid(t, got, "case `142-C` is Needs data, but no heading reads exactly `142-C`", "a blocked case needs a section headed `## 142-C` that says what would unblock it")
	for _, ok := range []string{table + "\n## 142-C\n\nNeeds a graded exam.\n", table + "\n### `142-C`\n\nNeeds a graded exam.\n"} {
		if err := domain.CheckCases(ok, "report", regressionWords); err != nil {
			t.Errorf("%q: refused: %v", ok, err)
		}
	}
	lookOnly := "| Case | Result |\n|---|---|\n| 142-C | Looks off |\n"
	if err := domain.CheckCases(lookOnly, "report", regressionWords); err != nil {
		t.Errorf("a row of another outcome needs a section: %v", err)
	}
}

func TestACaseTableOfOneColumnIsRefused(t *testing.T) {
	for _, doc := range []string{"| Case |\n|---|\n| a |\n", "# Runs\n\n| Result |\n|---|\n| Pass |\n"} {
		wantSaid(t, refusal(t, doc, nil), "has one column: a case table starts with a Case column and ends with a Result column")
	}
}

func TestARowWithNoCaseIdIsRefused(t *testing.T) {
	wantSaid(t, refusal(t, "| Case | Result |\n|---|---|\n|  | Pass |\n", nil), "row 1 of the case table above the first heading has no case id")
}

func TestEveryProblemIsNamedInOneRefusal(t *testing.T) {
	got := refusal(t, "| Case | Result |\n|---|---|\n| a | Nope |\n| a | Blocked |\n", nil)
	wantSaid(t, got, `"Nope"`, "is in row 1", "is Blocked, but")
}

func TestASummaryIsRefusedInTheWordsOfASummary(t *testing.T) {
	err := domain.CheckCases("| Case | Result |\n|---|---|\n| a | Nope |\n", "summary", nil)
	if !errors.Is(err, domain.ErrCaseTable) || !strings.HasPrefix(err.Error(), "the summary's case tables are wrong: ") {
		t.Errorf("got %v", err)
	}
}

func TestCountsGoUnderTheTitleAndUnderEachGroupWhenThereAreSeveral(t *testing.T) {
	doc := "# Report\n\n## Web\n" + "| Case | Result |\n|---|---|\n| a | Pass |\n| b | Fail |\n\n" +
		"## API\n\n| Case | Result |\n|---|---|\n| c | Pass |\n"
	want := "# Report\n\n3 cases · 2 Pass · 1 Fail\n\n\n## Web\n\n2 cases · 1 Pass · 1 Fail\n\n" +
		"| Case | Result |\n|---|---|\n| a | Pass |\n| b | Fail |\n\n## API\n\n1 case · 1 Pass\n\n\n| Case | Result |\n|---|---|\n| c | Pass |\n"
	if got := domain.CountCases(doc, nil); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := domain.CaseRows(domain.CountCases(doc, nil), nil); len(got) != 3 {
		t.Errorf("the counted report reads %+v", got)
	}
}

func TestOneGroupGetsOnlyTheTopCountsLine(t *testing.T) {
	doc := "## Web\n\n| Case | Result |\n|---|---|\n| a | Blocked |\n\n## a\n\nNeeds a seed.\n"
	if got, want := domain.CountCases(doc, nil), "1 case · 1 Blocked\n\n"+doc; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheCheckRollsUpTheOutcomesWorstFirst(t *testing.T) {
	rows := func(outcomes ...domain.Outcome) []domain.CaseRow {
		var out []domain.CaseRow
		for _, o := range outcomes {
			out = append(out, domain.CaseRow{Case: string(o), Outcome: o})
		}
		return out
	}
	for _, c := range []struct {
		rows []domain.CaseRow
		want domain.CheckConclusion
	}{
		{rows(domain.OutcomePass, domain.OutcomeSkip), domain.CheckSuccess},
		{rows(domain.OutcomeSkip), domain.CheckSuccess},
		{rows(domain.OutcomePass, domain.OutcomeLook), domain.CheckNeutral},
		{rows(domain.OutcomeBlocked, domain.OutcomePass), domain.CheckNeutral},
		{rows(domain.OutcomeLook, domain.OutcomeFail, domain.OutcomeBlocked), domain.CheckFailure},
	} {
		if got, ok := domain.CasesCheck(c.rows); !ok || got != c.want {
			t.Errorf("%+v: got %q %v, want %q", c.rows, got, ok, c.want)
		}
	}
	if _, ok := domain.CasesCheck(nil); ok {
		t.Error("no rows rolled up into a check")
	}
}

func TestResultWordsAreRefusedWhenAReaderCouldNotTellThemApart(t *testing.T) {
	long := strings.Repeat("x", domain.MaxResultWordChars+1)
	many := make(domain.ResultWords, domain.MaxResultWords+1)
	for i := range many {
		many[i] = domain.ResultWord{Word: "w" + strings.Repeat("x", i), Outcome: domain.OutcomePass}
	}
	for _, c := range []struct {
		words domain.ResultWords
		want  string
	}{
		{domain.ResultWords{{Word: "", Outcome: domain.OutcomePass}}, "empty word"},
		{domain.ResultWords{{Word: long, Outcome: domain.OutcomePass}}, "longer than 40 characters"},
		{domain.ResultWords{{Word: "Pass", Outcome: domain.OutcomePass}, {Word: "pass", Outcome: domain.OutcomeFail}}, `"pass" is listed twice`},
		{domain.ResultWords{{Word: "Pass", Outcome: "good"}}, `stands for "good", which is not one of pass, fail, look, blocked, skip`},
		{domain.ResultWords{{Word: "✅ Pass", Outcome: domain.OutcomePass}}, "not plain text"},
		{domain.ResultWords{{Word: "a|b", Outcome: domain.OutcomePass}}, "not plain text"},
		{many, "more than 20"},
	} {
		if err := c.words.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.words, err, c.want)
		}
	}
	if err := regressionWords.Validate(); err != nil {
		t.Errorf("the Regression check's words are refused: %v", err)
	}
}

func TestARaisedRowKeepsTheNoteAfterItsWordAndTheCountsNameTheTasksWordsInItsOrder(t *testing.T) {
	doc := "## Web\n\n" + caseHead +
		"| a | 1 | n/a | n/a | Pass |\n" +
		"| b | 1 | n/a | n/a | ⚠️ Looks off<br>the badge covers the price<br>second line |\n" +
		"| c | 1 | n/a | n/a | Needs data<BR/>wants a card |\n" +
		"| d | 1 | n/a | n/a | Looks off |\n\n## c\n\nA card.\n"
	rows := domain.CaseRows(doc, regressionWords)
	if got := rows[1].Note; got != "the badge covers the price\nsecond line" {
		t.Errorf("note %q, want everything after the word's line", got)
	}
	if got := rows[2].Note; got != "wants a card" || rows[0].Note != "" || rows[3].Note != "" {
		t.Errorf("notes %q %q %q, want a note only where one was written", rows[0].Note, rows[2].Note, rows[3].Note)
	}
	raised := domain.RaisedRows(rows)
	if len(raised) != 3 || raised[0].Case != "b" || raised[1].Case != "c" || raised[2].Case != "d" {
		t.Fatalf("raised %+v, want b, c and d", raised)
	}
	if got, want := domain.RaisedCounts(rows, regressionWords), "2 Looks off · 1 Needs data"; got != want {
		t.Errorf("counts %q, want %q", got, want)
	}
	if got := domain.RaisedCounts(domain.CaseRows(doc, nil), nil); got != "2 Looks off" {
		t.Errorf("counts %q under the default words, want only the Looks off rows it knows", got)
	}
}

const caveatDoc = "| Case | Result |\n|---|---|\n" +
	"| a | Pass (on replay) |\n" +
	"| b | Pass (not compared with main) |\n" +
	"| c | ✅ Pass (on replay, not compared with main) |\n" +
	"| d | Pass |\n" +
	"| e | Looks off<br>the badge covers the price |\n"

func TestTheCountsLineCountsEachCaveatOfAWord(t *testing.T) {
	want := "5 cases · 4 Pass (2 on replay, 2 not compared with main) · 1 Looks off\n\n" + caveatDoc
	if got := domain.CountCases(caveatDoc, regressionWords); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestACaveatIsReadFromTheBracketsAfterTheWord(t *testing.T) {
	pass := func(id string, caveats ...string) domain.CaseRow {
		return domain.CaseRow{Case: id, Result: "Pass", Outcome: domain.OutcomePass, Caveats: caveats}
	}
	want := []domain.CaseRow{
		pass("a", "on replay"), pass("b", "not compared with main"), pass("c", "on replay", "not compared with main"), pass("d"),
		{Case: "e", Result: "Looks off", Outcome: domain.OutcomeLook, Note: "the badge covers the price"},
	}
	if got := domain.CaseRows(caveatDoc, regressionWords); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	noted := "| Case | Result |\n|---|---|\n| a | Pass (on replay)<br>Same before |\n"
	wantNoted := []domain.CaseRow{{Case: "a", Result: "Pass", Outcome: domain.OutcomePass, Note: "Same before", Caveats: []string{"on replay"}}}
	if got := domain.CaseRows(noted, regressionWords); !reflect.DeepEqual(got, wantNoted) {
		t.Errorf("got %+v, want %+v", got, wantNoted)
	}
}

func TestACaveatedReportPassesAndABrokenCaveatIsRefusedAsAnUnknownWord(t *testing.T) {
	if err := domain.CheckCases(caveatDoc, "report", regressionWords); err != nil {
		t.Errorf("a report with caveats is refused: %v", err)
	}
	for _, line := range []string{"Pass ()", "Pass (a, )", "Maybe (on replay)"} {
		got := refusal(t, "| Case | Result |\n|---|---|\n| a | "+line+" |\n", regressionWords)
		wantSaid(t, got, "case `a`", strconv.Quote(line),
			"not one of this task's result words: write one of Pass, Regression, Already failing, Looks off, Needs data")
	}
}

func TestAWordThatHoldsBracketsReadsAsTheWordBeforeAnyCaveat(t *testing.T) {
	words := domain.ResultWords{{Word: "Pass (manual)", Outcome: domain.OutcomePass}, {Word: "Looks off", Outcome: domain.OutcomeLook}}
	doc := "| Case | Result |\n|---|---|\n| a | Pass (manual) |\n| b | Pass (manual) (on replay) |\n"
	want := []domain.CaseRow{
		{Case: "a", Result: "Pass (manual)", Outcome: domain.OutcomePass},
		{Case: "b", Result: "Pass (manual)", Outcome: domain.OutcomePass, Caveats: []string{"on replay"}},
	}
	if got := domain.CaseRows(doc, words); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestEachGroupsCountsLineCarriesItsOwnCaveats(t *testing.T) {
	doc := "# Report\n\n## Web\n\n| Case | Result |\n|---|---|\n| a | Pass (on replay) |\n| b | Pass |\n\n" +
		"## API\n\n| Case | Result |\n|---|---|\n| c | Pass (not compared with main) |\n| d | Regression (seen once) |\n"
	got := domain.CountCases(doc, regressionWords)
	wantSaid(t, got,
		"# Report\n\n4 cases · 3 Pass (1 on replay, 1 not compared with main) · 1 Regression (1 seen once)\n",
		"## Web\n\n2 cases · 2 Pass (1 on replay)\n",
		"## API\n\n2 cases · 1 Pass (1 not compared with main) · 1 Regression (1 seen once)\n")
}

func TestACaveatWrittenTwiceInOneRowCountsOnce(t *testing.T) {
	doc := "| Case | Result |\n|---|---|\n| a | Pass (on replay, on replay) |\n"
	if got, want := domain.CountCases(doc, regressionWords), "1 case · 1 Pass (1 on replay)\n\n"+doc; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := domain.CaseRows(doc, regressionWords); len(got) != 1 || !reflect.DeepEqual(got[0].Caveats, []string{"on replay"}) {
		t.Errorf("got %+v", got)
	}
}
