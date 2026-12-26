package domain_test

import (
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const standingData = `[{"case":"login","evidence":["shots/a.png"],"result":"Pass"},{"case":"export","result":"Fail"},{"case":"deploy","result":"Blocked","reason":"no staging key"}]`

func TestAnOutputsSpecReadsItsCasesFromTheCheckTableAndNotFromTheReport(t *testing.T) {
	d := sectionThree(t)
	spec := domain.TaskSpec{Outputs: d}
	checked, err := d.Check("cases", "cases.json", []byte(standingData), files, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	report := domain.ResultVersion{N: 1, Output: "report", Summary: "| Case | Result |\n|---|---|\n| decoy | Fail |\n"}
	if _, ok := spec.StandingCases([]domain.ResultVersion{report}); ok {
		t.Errorf("the table is read before its output has a version")
	}
	table, ok := spec.StandingCases([]domain.ResultVersion{report, {N: 2, Output: "cases", Summary: checked.Drawn}})
	if !ok || !slices.Equal(table.Header, []string{"case", "evidence", "result", "reason"}) {
		t.Fatalf("table %+v, %v, want the header of the drawn table", table, ok)
	}
	var got []string
	for _, r := range table.Rows {
		got = append(got, r.Case+":"+r.Result)
	}
	if want := []string{"login:Pass", "export:Fail", "deploy:Blocked"}; !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
	if last := table.Rows[2]; last.Cells[3] != "no staging key" || last.Outcome != domain.OutcomeBlocked {
		t.Errorf("the blocked row %+v lacks its reason cell or its outcome", last)
	}
}

func TestASpecWithNoCheckReadsTheCaseTableOfTheStandingReport(t *testing.T) {
	spec := domain.TaskSpec{Results: caseWords}
	versions := []domain.ResultVersion{
		{N: 1, Summary: "| Case | Result |\n|---|---|\n| a | Fail |\n"},
		{N: 2, Summary: "| Case | Result |\n|---|---|\n| a | Pass |\n| b | Blocked |\n"},
		{N: 3, Summary: "| Case | Result |\n|---|---|\n| a | Fail |\n", WithdrawnBy: 4},
	}
	table, ok := spec.StandingCases(versions)
	rows := table.CaseRows()
	if !ok || len(rows) != 2 || rows[0].Result != "Pass" || rows[1].Outcome != domain.OutcomeBlocked {
		t.Errorf("rows %+v, %v, want the two rows of version 2", rows, ok)
	}
	if _, ok := spec.StandingCases(nil); ok {
		t.Errorf("a run with no version has a table")
	}
}
