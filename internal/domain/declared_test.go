package domain_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// caseWords are the words of the section 3 cases table's result column.
var caseWords = domain.ResultWords{
	{Word: "Pass", Outcome: domain.OutcomePass},
	{Word: "Looks off", Outcome: domain.OutcomeLook},
	{Word: "Fail", Outcome: domain.OutcomeFail},
	{Word: "Blocked", Outcome: domain.OutcomeBlocked},
}

// casesDecl is the outputs block of the section 3 spec: a report page and a cases table.
func casesDecl() []domain.OutputDecl {
	return []domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "case", Type: domain.ColumnText, Unique: true},
			{Name: "evidence", Type: domain.ColumnFiles, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Pass"}},
			{Name: "result", Type: domain.ColumnChoice, Of: caseWords},
			{Name: "reason", Type: domain.ColumnText, RequiredWhen: &domain.WhenDecl{Column: "result", Word: "Blocked"}},
		}},
	}
}

func declared(t *testing.T, outs []domain.OutputDecl, check string) domain.Declared {
	t.Helper()
	d, errs := domain.DeclareOutputs(outs, check)
	if len(errs) > 0 {
		t.Fatalf("DeclareOutputs refused a good declaration: %v", errs)
	}
	return d
}

func sectionThree(t *testing.T) domain.Declared {
	t.Helper()
	return declared(t, casesDecl(), "cases.result")
}

// files says the publish holds the two screenshots.
func files(p string) bool { return p == "shots/a.png" || p == "shots/b.png" }

func TestDeclareOutputsRefuses(t *testing.T) {
	for _, tt := range refusalCases {
		t.Run(tt.name, func(t *testing.T) { checkRefusal(t, tt) })
	}
}

// casesWith is the section 3 outputs with the cases table's columns edited.
func casesWith(edit func(cols []domain.ColumnDecl) []domain.ColumnDecl) []domain.OutputDecl {
	outs := casesDecl()
	outs[1].Columns = edit(outs[1].Columns)
	return outs
}

// refusalCases are declarations DeclareOutputs refuses.
var refusalCases = []refusalCase{
	{
		"no outputs",
		[]domain.OutputDecl{},
		"", "", "", "",
		"outputs lists no output: leave the key out to publish any page or file",
	},
	{
		"no type",
		[]domain.OutputDecl{{Name: "report"}},
		"", "report", "", "type",
		`the output "report" has no type: write one of page, file, table, record`,
	},
	{
		"unknown type",
		[]domain.OutputDecl{{Name: "report", Type: "link"}},
		"", "report", "", "type",
		`the output "report" has the type "link", which is not one of page, file, table, record`,
	},
	{
		"bad name",
		[]domain.OutputDecl{{Name: "-report", Type: domain.OutputPage}},
		"", "-report", "", "",
		`the output name "-report" is not one: an output's name is 1 to 60 letters`,
	},
	{
		"columns on a page",
		[]domain.OutputDecl{{Name: "report", Type: domain.OutputPage, Columns: []domain.ColumnDecl{{Name: "a", Type: domain.ColumnText}}}},
		"", "report", "", "columns", `the output "report" is a page, which has no columns: only a table or a record has columns`,
	},
	{
		"table without columns",
		[]domain.OutputDecl{{Name: "cases", Type: domain.OutputTable}},
		"", "cases", "", "columns",
		`the table "cases" has no columns: list each column with its type`,
	},
	{
		"column without type", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[0].Type = ""; return c }), "", "cases", "case", "type",
		`the column "case" of "cases" has no type: write one of text, number, date, choice, files, link`,
	},
	{
		"column of unknown type", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[0].Type = "url"; return c }), "", "cases", "case", "type",
		`the column "case" of "cases" has the type "url", which is not one of text, number, date, choice, files, link`,
	},
	{
		"unique on a record",
		[]domain.OutputDecl{{Name: "summary", Type: domain.OutputRecord, Columns: []domain.ColumnDecl{{Name: "total", Type: domain.ColumnNumber, Unique: true}}}},
		"", "summary", "total", "unique", `the column "total" of "summary" is unique, which only a column of a table may be`,
	},
	{
		"unique on a choice column", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[2].Unique = true; return c }), "", "cases", "result", "unique",
		`the column "result" of "cases" is unique, but a choice column cannot be: make a text, number, date or link column unique`,
	},
	{
		"choice with no of", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[2].Of = nil; return c }), "", "cases", "result", "of",
		`the column "result" of "cases" is a choice with no words: list each word under of with its outcome, one of pass, fail, look, blocked, skip`,
	},
	{
		"of on a text column", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[3].Of = caseWords; return c }), "", "cases", "reason", "of",
		`the column "reason" of "cases" has of, which only a choice column has`,
	},
	{"of with a word twice", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl {
		c[2].Of = append(slicesClone(caseWords), domain.ResultWord{Word: "pass", Outcome: domain.OutcomePass})
		return c
	}), "", "cases", "result", "of", `the column "result" of "cases": the result word "pass" is listed twice`},
	{
		"required_when with no word", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl {
			c[3].RequiredWhen = &domain.WhenDecl{Column: "result"}
			return c
		}),
		"", "cases", "reason", "required_when", `required_when of the column "reason" in "cases" names one column and one word, as {result: Pass}`,
	},
	{"required_when naming a missing column", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl {
		c[3].RequiredWhen = &domain.WhenDecl{Column: "outcome", Word: "Blocked"}
		return c
	}), "", "cases", "reason", "required_when", `required_when of the column "reason" in "cases" names "outcome", which is not a choice column of "cases"`},
	{"required_when naming a text column", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl {
		c[3].RequiredWhen = &domain.WhenDecl{Column: "case", Word: "Blocked"}
		return c
	}), "", "cases", "reason", "required_when", `required_when of the column "reason" in "cases" names "case", which is not a choice column of "cases"`},
	{"required_when naming a missing word", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl {
		c[3].RequiredWhen = &domain.WhenDecl{Column: "result", Word: "Stuck"}
		return c
	}), "", "cases", "reason", "required_when", `required_when of the column "reason" in "cases" names the word "Stuck", which is not one of Pass, Looks off, Fail, Blocked`},
	{
		"required with required_when", casesWith(func(c []domain.ColumnDecl) []domain.ColumnDecl { c[3].Required = true; return c }), "", "cases", "reason", "required_when",
		`the column "reason" of "cases" has both required and required_when: keep one`,
	},
	{
		"check.from without a dot", casesDecl(), "cases", "", "", "check",
		`check.from is "cases": write the output and its column, as cases.result`,
	},
	{
		"check.from naming an undeclared output", casesDecl(), "results.result", "", "", "check",
		`check.from names the output "results", which this saved task does not declare: it declares report, cases`,
	},
	{
		"check.from naming a page", casesDecl(), "report.result", "", "", "check",
		`check.from names "report", which is a page output: the check reads a column of a table or a record`,
	},
	{
		"check.from naming a missing column", casesDecl(), "cases.outcome", "", "", "check",
		`check.from names the column "outcome", which "cases" does not have: it has case, evidence, result, reason`,
	},
	{
		"check.from naming a text column", casesDecl(), "cases.reason", "", "", "check",
		`check.from names the column "reason" of "cases", which is a text column: the check reads a choice column`,
	},
	{
		"check with no outputs", nil, "cases.result", "", "", "check",
		"check needs outputs: declare the output and its choice column under outputs",
	},
}

// refusalCase is a declaration DeclareOutputs refuses, and where and how it says so.
type refusalCase struct {
	name                string
	outs                []domain.OutputDecl
	check               string
	output, column, key string
	msg                 string
}

func checkRefusal(t *testing.T, tt refusalCase) {
	t.Helper()
	d, errs := domain.DeclareOutputs(tt.outs, tt.check)
	if !d.None() {
		t.Errorf("a refused declaration declares something")
	}
	e, ok := findRefusal(errs, tt.msg)
	if !ok {
		t.Errorf("refusals %v do not say %q", errs, tt.msg)
		return
	}
	if e.Output != tt.output || e.Column != tt.column || e.Key != tt.key {
		t.Errorf("refusal %q is at output %q column %q key %q, want %q %q %q", e.Msg, e.Output, e.Column, e.Key, tt.output, tt.column, tt.key)
	}
	if e.Error() != e.Msg {
		t.Errorf("Error() = %q, want the message", e.Error())
	}
}

// findRefusal is the first refusal that says msg.
func findRefusal(errs []domain.DeclError, msg string) (domain.DeclError, bool) {
	for _, e := range errs {
		if strings.Contains(e.Msg, msg) {
			return e, true
		}
	}
	return domain.DeclError{}, false
}

func slicesClone(ws domain.ResultWords) domain.ResultWords {
	return append(domain.ResultWords(nil), ws...)
}

func TestDeclareOutputsGivesEveryRefusal(t *testing.T) {
	outs := casesDecl()
	outs[0].Type = ""
	outs[1].Columns[2].Unique = true
	_, errs := domain.DeclareOutputs(outs, "cases")
	if len(errs) != 3 {
		t.Fatalf("got %d refusals, want 3 (no type, unique choice, check.from): %v", len(errs), errs)
	}
}

func TestDeclaredReadsBack(t *testing.T) {
	d := sectionThree(t)
	if d.None() {
		t.Fatal("a declaration declares nothing")
	}
	if got := d.Main().Name(); got != "report" {
		t.Errorf("Main = %q, want report", got)
	}
	if got := d.Names(); got != "report, cases" {
		t.Errorf("Names = %q", got)
	}
	o, ok := d.Output("CASES")
	if !ok || o.Name() != "cases" || o.Type() != domain.OutputTable {
		t.Errorf("Output(CASES) = %q %q %v", o.Name(), o.Type(), ok)
	}
	if got := d.CheckWords().List(); got != "Pass, Looks off, Fail, Blocked" {
		t.Errorf("CheckWords = %q", got)
	}
	if words := declared(t, casesDecl(), "").CheckWords(); words != nil {
		t.Errorf("CheckWords without check = %v, want nil", words)
	}
	if !(domain.Declared{}).None() {
		t.Error("the zero Declared declares something")
	}
	if d, errs := domain.DeclareOutputs(nil, ""); len(errs) > 0 || !d.None() {
		t.Errorf("nothing declared gives %v, None %v", errs, d.None())
	}
}

func TestDeclaredRulesNameEachOutputAndColumn(t *testing.T) {
	rules := sectionThree(t).Rules()
	for _, want := range []string{
		"report (page)", "cases (table)", "case", "evidence", "result", "reason",
		"Pass, Looks off, Fail, Blocked", "required when result is Blocked", "publish report first",
	} {
		if !strings.Contains(strings.ToLower(rules), strings.ToLower(want)) {
			t.Errorf("rules do not say %q:\n%s", want, rules)
		}
	}
	for _, never := range []string{"comment", "pull request", "case tables", "spec", "forge", "team", "harness"} {
		if strings.Contains(strings.ToLower(rules), never) {
			t.Errorf("rules say %q:\n%s", never, rules)
		}
	}
}
