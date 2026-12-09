package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const resultsHead = "| Result | Case | What happened |\n|---|---|---|\n"

var resultRowCases = []struct {
	name, in string
	want     []domain.ResultRow
}{
	{
		"a row gives its result word, its case id and what happened",
		resultsHead + "| regression | `add-trims-spaces` spaces are removed | Head stores it. [proof](#a) |",
		[]domain.ResultRow{{Result: "regression", Case: "add-trims-spaces", What: "Head stores it. [proof](#a)"}},
	},
	{
		"the whole result cell counts, in lower case with its spaces collapsed, and the first code span of the case",
		resultsHead + "| Failed  (base unknown) | see `one` and `two` | x |",
		[]domain.ResultRow{{Result: "failed (base unknown)", Case: "one", What: "x"}},
	},
	{
		"a case with no code span has no id",
		resultsHead + "| passed | home title | ok |",
		[]domain.ResultRow{{Result: "passed", Case: "", What: "ok"}},
	},
	{
		"a capitalised result word is read in lower case",
		resultsHead + "| Blocked | `a` | x |",
		[]domain.ResultRow{{Result: "blocked", Case: "a", What: "x"}},
	},
	{
		"an escaped pipe stays in its cell as a pipe",
		resultsHead + "| blocked | `a` | `ls \\| wc` exit 1: e. Needs: n. |",
		[]domain.ResultRow{{Result: "blocked", Case: "a", What: "`ls | wc` exit 1: e. Needs: n."}},
	},
	{
		"a pipe inside a code span does not end the cell",
		resultsHead + "| blocked | `a` | `ls | wc` exit 1: e. Needs: n. |",
		[]domain.ResultRow{{Result: "blocked", Case: "a", What: "`ls | wc` exit 1: e. Needs: n."}},
	},
	{
		"a backtick that never closes is plain text, so a pipe after it ends the cell",
		resultsHead + "| failed | `a` | it`s | extra |",
		[]domain.ResultRow{{Result: "failed", Case: "a", What: "it`s"}},
	},
	{
		"a row inside a fold is read",
		"<details><summary>1 passed</summary>\n\n" + resultsHead + "| passed | `b` | [proof](#b) |\n\n</details>",
		[]domain.ResultRow{{Result: "passed", Case: "b", What: "[proof](#b)"}},
	},
	{
		"every table of the summary is read, in order",
		resultsHead + "| failed | `a` | x |\n\n<details><summary>s</summary>\n\n" + resultsHead + "| passed | `b` | y |\n</details>",
		[]domain.ResultRow{{Result: "failed", Case: "a", What: "x"}, {Result: "passed", Case: "b", What: "y"}},
	},
	{
		"cells are trimmed and the closing pipe may be left off",
		"|Result|  Case |What happened  |\n|:--|--:|:-:|\n|blocked|`a`|  x  \n",
		[]domain.ResultRow{{Result: "blocked", Case: "a", What: "x"}},
	},
	{
		"a short row has empty cells",
		resultsHead + "| blocked | `a` |",
		[]domain.ResultRow{{Result: "blocked", Case: "a", What: ""}},
	},
	{
		"another header is no results table",
		"| Flow | Case | What happened |\n|---|---|---|\n| blocked | `a` | not run |",
		nil,
	},
	{
		"a header that differs in case is no results table",
		"| result | case | what happened |\n|---|---|---|\n| blocked | `a` | not run |",
		nil,
	},
	{
		"a header with no separator after it is no results table",
		"| Result | Case | What happened |\n| blocked | `a` | not run |",
		nil,
	},
	{
		"the table ends at the first line that is no row",
		resultsHead + "| failed | `a` | x |\nmore text\n| blocked | `b` | y |",
		[]domain.ResultRow{{Result: "failed", Case: "a", What: "x"}},
	},
	{"a summary with no table has no rows", "blocked: app did not start", nil},
}

func TestResultRowsReadsTheRowsOfEveryResultsTable(t *testing.T) {
	for _, c := range resultRowCases {
		t.Run(c.name, func(t *testing.T) {
			if got := domain.ResultRows(c.in); !slices.Equal(got, c.want) {
				t.Errorf("ResultRows(%q) = %+v, want %+v", c.in, domain.ResultRows(c.in), c.want)
			}
		})
	}
}

// The rows the spec shows, as the product sees a summary: cleaned first.
const (
	rowSeed      = "| blocked | `teacher-preview` | `make seed-teacher` exit 1: relation \"modules\" does not exist. Needs: seed schema at head. |"
	rowLaunch    = "| blocked | `launch-web` | `\"$VERIFY/web.sh\" launch` exit 1: port 3187 is held by another process. Needs: free port 3187. |"
	rowLaunchE   = "| blocked | `launch-web` | `verify/web.sh launch` exit 1: port 3187 is held by another process. Needs: free port. |"
	rowNoSkill   = "| blocked | `verify` | `ls /skills/verify/SKILL.md` error: No such file or directory. Needs: a verify skill at repos/github.com/<owner>/<project>/verify/ in the team's home repo. |"
	rowNoSkillCl = "| blocked | `verify` | `ls /skills/verify/SKILL.md` error: No such file or directory. Needs: a verify skill at repos/github.com///verify/ in the team's home repo. |"
)

func TestABlockedRowThatSaysWhatWasTriedWhatWentWrongAndWhatIsNeededIsKept(t *testing.T) {
	cases := []struct{ name, in string }{
		{"the example in the blocked gate", resultsHead + rowSeed},
		{"the example in the comment", resultsHead + rowLaunchE},
		{"a launch row with a quoted command", resultsHead + rowLaunch},
		{"the row of a missing skill", resultsHead + rowNoSkill},
		{"an exit code of two words", resultsHead + "| blocked | `a` | `x` exit code 127: not found. Needs: x on the path. |"},
		{"an error and its text, with no exit", resultsHead + "| blocked | `a` | `x` error: refused. Needs: a key. |"},
		{"a command with an escaped pipe", resultsHead + "| blocked | `a` | `ls \\| wc` exit 1: e. Needs: n. |"},
		{"a command with a pipe in its code span", resultsHead + "| blocked | `a` | `ls | wc` exit 1: e. Needs: n. |"},
		{"a blocked row in a fold", "<details><summary>blocked</summary>\n\n" + resultsHead + rowSeed + "\n\n</details>"},
		{"a capital letter on the words", resultsHead + "| Blocked | `a` | `x` Exit 1: e. NEEDS: n. |"},
		{"a bare row of another result", resultsHead + "| failed | `a` | not run |\n| passed | `b` | |"},
		{"a bare blocked row under another header", "| Flow | Case | What happened |\n|---|---|---|\n| blocked | `a` | not run |"},
		{"a bare blocked row in a table with no header at all", "| blocked | `a` | not run |"},
		{"the word blocked outside a table", "blocked: not run"},
		{"a result word that only starts with blocked", resultsHead + "| blockedish | `a` | not run |"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := domain.CleanSummary(c.in); err != nil {
				t.Errorf("CleanSummary refused it: %v", err)
			}
		})
	}
}

func TestTheRowOfAMissingSkillIsCleanedBeforeTheGateReadsIt(t *testing.T) {
	got, err := domain.CleanSummary(resultsHead + rowNoSkill)
	if err != nil || got != strings.TrimSpace(resultsHead+rowNoSkillCl) {
		t.Errorf("CleanSummary = %q, %v", got, err)
	}
}

const (
	cmd   = "no command in backticks"
	fault = "no `exit` code or `error:` text"
	needs = "no `Needs:` text"
)

var blockedGapCases = []struct {
	name, row string
	missing   []error
	says      string
}{
	{
		"a bare not run", "| blocked | `teacher-preview` | not run |",
		[]error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds},
		"row `teacher-preview` has " + cmd + ", " + fault + ", " + needs,
	},
	{
		"an empty cell", "| blocked | `a` | |",
		[]error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds},
		"row `a` has ",
	},
	{
		"a capitalised bare row", "| Blocked | `a` | not run |",
		[]error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds},
		"row `a` has ",
	},
	{
		"no command", "| blocked | `a` | exit 1: e. Needs: n. |",
		[]error{domain.ErrBlockedNoCommand},
		"row `a` has " + cmd + "\n",
	},
	{
		"an empty code span is no command", "| blocked | `a` | ` ` exit 1: e. Needs: n. |",
		[]error{domain.ErrBlockedNoCommand},
		"row `a` has " + cmd + "\n",
	},
	{
		"no error", "| blocked | `a` | `x` did not work. Needs: n. |",
		[]error{domain.ErrBlockedNoError},
		"row `a` has " + fault + "\n",
	},
	{
		"exit with no code", "| blocked | `a` | `x` exit: e. Needs: n. |",
		[]error{domain.ErrBlockedNoError},
		"row `a` has " + fault + "\n",
	},
	{
		"error with no colon", "| blocked | `a` | `x` error no such file. Needs: n. |",
		[]error{domain.ErrBlockedNoError},
		"row `a` has " + fault + "\n",
	},
	{
		"error with no text after the colon", "| blocked | `a` | `x` error: Needs: n. |",
		[]error{domain.ErrBlockedNoError},
		"row `a` has " + fault + "\n",
	},
	{
		"an exit that only sits in the command", "| blocked | `a` | `exit 1` it failed. Needs: n. |",
		[]error{domain.ErrBlockedNoError},
		"row `a` has " + fault + "\n",
	},
	{
		"no needs", "| blocked | `a` | `x` exit 1: e. |",
		[]error{domain.ErrBlockedNoNeeds},
		"row `a` has " + needs + "\n",
	},
	{
		"needs with no text", "| blocked | `a` | `x` exit 1: e. Needs: |",
		[]error{domain.ErrBlockedNoNeeds},
		"row `a` has " + needs + "\n",
	},
	{
		"a blocked result with more words is still gated", "| Blocked  (base unknown) | `a` | not run |",
		[]error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds},
		"row `a` has ",
	},
	{
		"a row with no case id is named by its place", "| blocked | the home page | not run |",
		[]error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds},
		"row 1 has ",
	},
}

func TestABlockedRowThatLacksAPartIsRefusedWithTheRowAndEachMissingPart(t *testing.T) {
	for _, c := range blockedGapCases {
		t.Run(c.name, func(t *testing.T) {
			_, err := domain.CleanSummary(resultsHead + c.row + "\n")
			wantRefusal(t, err, c.missing, c.says)
		})
	}
}

func wantRefusal(t *testing.T, err error, missing []error, says string) {
	t.Helper()
	if !errors.Is(err, domain.ErrSummaryBlocked) {
		t.Fatalf("got %v", err)
	}
	for _, part := range []error{domain.ErrBlockedNoCommand, domain.ErrBlockedNoError, domain.ErrBlockedNoNeeds} {
		if got, want := errors.Is(err, part), slices.Contains(missing, part); got != want {
			t.Errorf("errors.Is(%q) = %v, want %v", part, got, want)
		}
	}
	if !strings.Contains(err.Error()+"\n", says) {
		t.Errorf("the refusal %q lacks %q", err, says)
	}
}

func TestTheRefusalOfABareNotRunRowSaysEverythingOnOneLine(t *testing.T) {
	_, err := domain.CleanSummary(resultsHead + "| blocked | `teacher-preview` | not run |")
	const want = "a blocked row must say what was tried, what went wrong and what is needed: " +
		"row `teacher-preview` has no command in backticks, no `exit` code or `error:` text, no `Needs:` text"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestEveryBadBlockedRowIsNamedInOneRefusalAndTheOthersAreLeftOut(t *testing.T) {
	in := resultsHead + rowSeed + "\n| blocked | `first` | not run |\n| blocked | `second` | `x` exit 1: e. |\n"
	_, err := domain.CleanSummary(in)
	if err == nil || !strings.Contains(err.Error(), "row `first`") || !strings.Contains(err.Error(), "row `second` has no `Needs:` text") || strings.Contains(err.Error(), "teacher-preview") {
		t.Errorf("got %v", err)
	}
}

func TestTheGateIsLookedAtAfterTheFoldsAndTheCap(t *testing.T) {
	_, err := domain.CleanSummary(resultsHead + "| blocked | `a` | not run |\n<details>")
	if !errors.Is(err, domain.ErrSummaryFolds) {
		t.Errorf("broken folds: %v", err)
	}
	_, err = domain.CleanSummary(resultsHead + "| blocked | `a` | not run |\n" + strings.Repeat("a", domain.MaxSummaryBytes))
	if !errors.Is(err, domain.ErrSummaryTooLong) {
		t.Errorf("too long: %v", err)
	}
}
