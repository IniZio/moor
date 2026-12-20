package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var actWords = domain.ResultWords{{Word: "Fix", Outcome: domain.OutcomeFail}, {Word: "Check", Outcome: domain.OutcomeLook}, {Word: "Fine", Outcome: domain.OutcomePass}}

func TestACaseTableKeepsItsHeaderAndEachRowsCellsAsPlainText(t *testing.T) {
	doc := "| Case | Where | Result |\n|---|---|---|\n| `vite`: CVE-1 | [web](https://x) | **Fix**<br>since Monday |\n"
	got := domain.ReadCaseTable(doc, actWords)
	if !slices.Equal(got.Header, []string{"Case", "Where", "Result"}) || len(got.Rows) != 1 {
		t.Fatalf("table %+v", got)
	}
	if want := []string{"vite: CVE-1", "web", "Fix"}; !slices.Equal(got.Rows[0].Cells, want) {
		t.Errorf("cells %q, want %q", got.Rows[0].Cells, want)
	}
}

func TestUntoldKeepsTheRowsToActOnThatTheRunBeforeDidNotRaise(t *testing.T) {
	row := func(c string, o domain.Outcome) domain.TableRow {
		return domain.TableRow{CaseRow: domain.CaseRow{Case: c, Outcome: o}}
	}
	now := []domain.TableRow{row("a", domain.OutcomeFail), row("b", domain.OutcomeLook), row("c", domain.OutcomeFail), row("d", domain.OutcomePass)}
	before := []domain.TableRow{row("a", domain.OutcomeLook), row("c", domain.OutcomePass)}
	var got []string
	for _, r := range domain.Untold(now, before) {
		got = append(got, r.Case)
	}
	if want := []string{"b", "c"}; !slices.Equal(got, want) {
		t.Errorf("untold %v, want %v", got, want)
	}
}

func TestATallyCountsWhatEachOutcomeAsksOfAPerson(t *testing.T) {
	row := func(o domain.Outcome) domain.TableRow { return domain.TableRow{CaseRow: domain.CaseRow{Outcome: o}} }
	a := domain.Announcement{Rows: []domain.TableRow{row(domain.OutcomeLook), row(domain.OutcomeFail), row(domain.OutcomeFail)}}
	if got := a.Tally(); got != "2 to fix, 1 to check" {
		t.Errorf("tally %q", got)
	}
}
