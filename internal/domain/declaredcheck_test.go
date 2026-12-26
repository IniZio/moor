package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestDeclaredCheckRefusesWrongOutputOrEntry(t *testing.T) {
	d := sectionThree(t)
	tests := []struct {
		name, output, entry string
		published           []string
		want                string
	}{
		{"undeclared", "notes", "notes.md", []string{"report"}, `this task declares the outputs report, cases: publish one of those names, not "notes"`},
		{"before main", "cases", "cases.json", nil, "publish report first: it is this task's main output, and the others follow it"},
		{"page as png", "report", "shot.png", nil, `report is a page: publish an .html page or an .md report as its entry, not "shot.png"`},
		{"table as png", "cases", "shot.png", []string{"report"}, `cases is a table: publish a .json list of rows or a .csv file with a header line as its entry, not "shot.png"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := d.Check(tt.output, tt.entry, []byte("[]"), files, tt.published)
			if !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Check = %v, want ErrBadOutput saying %q", err, tt.want)
			}
		})
	}
	if c, err := d.Check("report", "index.html", nil, files, nil); err != nil || c.Drawn != "" || c.Cases != nil {
		t.Errorf("a page publish = %+v, %v; want nothing drawn", c, err)
	}
	checkRecordEntries(t)
}

// checkRecordEntries checks that a record takes one row from .csv or .json, and nothing else.
func checkRecordEntries(t *testing.T) {
	t.Helper()
	rec := declared(t, []domain.OutputDecl{{Name: "summary", Type: domain.OutputRecord, Columns: []domain.ColumnDecl{{Name: "total", Type: domain.ColumnNumber}}}}, "")
	_, err := rec.Check("summary", "summary.csv", []byte("total\n1\n2\n"), files, nil)
	if !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), "summary.csv has 2 rows, and a record holds one") {
		t.Errorf("a two-row record = %v", err)
	}
	if _, err := rec.Check("summary", "summary.json", []byte(`{"total": 3}`), files, nil); err != nil {
		t.Errorf("a one-row record is refused: %v", err)
	}
	if _, err := rec.Check("summary", "summary.txt", nil, files, nil); !errors.Is(err, domain.ErrBadOutput) ||
		!strings.Contains(err.Error(), `summary is a record: publish a .json object or a .csv file with a header line and one row, not "summary.txt"`) {
		t.Errorf("a record as txt = %v", err)
	}
}

func TestDeclaredCheckRefusesRowsByRule(t *testing.T) {
	d := sectionThree(t)
	tests := []struct{ name, data, want string }{
		{
			"blocked without reason", `[{"case":"a","evidence":["shots/a.png"],"result":"Pass"},{"case":"b","result":"Blocked"}]`,
			"row 2 has no reason, which is required when result is Blocked",
		},
		{
			"pass without evidence", `[{"case":"a","evidence":["shots/a.png"],"result":"Pass"},{"case":"b","result":"Pass"}]`,
			"row 2 has no evidence, which is required when result is Pass",
		},
		{
			"unknown word", `[{"case":"a","result":"Maybe"}]`,
			`row 1 has result "Maybe", which is not one of Pass, Looks off, Fail, Blocked`,
		},
		{
			"repeated case", `[{"case":"a","result":"Fail"},{"case":"a","result":"Fail"}]`,
			`row 2 has case "a", which row 1 has too: each case is unique`,
		},
		{
			"evidence not published", `[{"case":"a","evidence":["shots/c.png"],"result":"Pass"}]`,
			`row 1 has evidence "shots/c.png", which is not a file of this publish: put the file in the folder and name its path inside it`,
		},
		{
			"undeclared column", `[{"case":"a","result":"Fail","owner":"me"}]`,
			`row 1 has the column "owner", which cases does not declare: it declares case, evidence, result, reason`,
		},
		{
			"number as text", `[{"case":7,"result":"Fail"}]`,
			"row 1 has case as a number: write it as text",
		},
		{"no result", `[{"case":"a"}]`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkRowRefusal(t, d, tt.data, tt.want) })
	}
}

// checkRowRefusal checks that publishing data to cases is refused saying want, or taken when want is "".
func checkRowRefusal(t *testing.T, d domain.Declared, data, want string) {
	t.Helper()
	_, err := d.Check("cases", "cases.json", []byte(data), files, []string{"report"})
	if want == "" {
		if err != nil {
			t.Errorf("a row with no result is refused: %v", err)
		}
		return
	}
	if !errors.Is(err, domain.ErrBadOutput) {
		t.Fatalf("Check = %v, want ErrBadOutput", err)
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "cases.json has rows that do not fit its columns: ") || !strings.HasSuffix(msg, "Fix cases.json and publish again") ||
		!strings.Contains(msg, want) {
		t.Errorf("Check said %q, want it to say %q", msg, want)
	}
}

func TestDeclaredCheckNumberDateLink(t *testing.T) {
	d := declared(t, []domain.OutputDecl{{Name: "runs", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
		{Name: "took", Type: domain.ColumnNumber}, {Name: "on", Type: domain.ColumnDate}, {Name: "where", Type: domain.ColumnLink, Required: true},
	}}}, "")
	_, err := d.Check("runs", "runs.csv", []byte("took,on,where\nfast,26/12,ftp://x\n,,\n"), files, nil)
	for _, want := range []string{
		`row 1 has took "fast", which is not a number`,
		`row 1 has on "26/12", which is not a date: write it as 2026-12-26`,
		`row 1 has where "ftp://x", which is not a link: write a full http or https address`,
		"row 2 has no where: it is required",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Check = %v, want it to say %q", err, want)
		}
	}
	if _, err := d.Check("runs", "runs.json", []byte(`[{"took":1.5,"on":"2026-12-26","where":"https://moor.example/a"}]`), files, nil); err != nil {
		t.Errorf("good row refused: %v", err)
	}
}

func TestDeclaredCheckCapsRefusals(t *testing.T) {
	d := sectionThree(t)
	var rows []string
	for range 25 {
		rows = append(rows, `{"case":"a","result":"Maybe"}`)
	}
	_, err := d.Check("cases", "cases.json", []byte("["+strings.Join(rows, ",")+"]"), files, []string{"report"})
	if err == nil || !strings.Contains(err.Error(), "and ") || strings.Contains(err.Error(), "row 25 has result") {
		t.Errorf("25 bad rows gave %v, want the first 20 and a count of the rest", err)
	}
}

func TestDeclaredCheckDrawsAndCheckCasesReadsBack(t *testing.T) {
	d := sectionThree(t)
	fromJSON := drawsJSONAndCSVAlike(t, d)
	allPass, err := d.Check("cases", "cases.json", []byte(`[{"case":"login","evidence":["shots/a.png"],"result":"Pass"}]`), files, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	versions := []domain.ResultVersion{
		{N: 1, Output: "report", Summary: "# Report"},
		{N: 2, Output: "cases", Summary: fromJSON.Drawn},
		{N: 3, Output: "cases", Summary: allPass.Drawn, WithdrawnBy: 4},
	}
	rows, ok := d.CheckCases(versions)
	if !ok {
		t.Fatal("CheckCases found no version")
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.Case+"="+r.Result)
	}
	if strings.Join(got, ",") != "login=Pass,cart=Pass,pay=Fail" {
		t.Errorf("rows = %v", got)
	}
	if c, ok := domain.CasesCheck(rows); !ok || c != domain.CheckFailure {
		t.Errorf("check = %q %v, want failure", c, ok)
	}
	if _, ok := d.CheckCases(versions[:1]); ok {
		t.Error("CheckCases read rows before the check output has a version")
	}
	if _, ok := declared(t, casesDecl(), "").CheckCases(versions); ok {
		t.Error("CheckCases read rows without a check")
	}
}

// drawsJSONAndCSVAlike publishes the same three cases as .json and as .csv, checks they draw the same table, and gives
// the .json publish.
func drawsJSONAndCSVAlike(t *testing.T, d domain.Declared) domain.Checked {
	t.Helper()
	jsonRows := `[{"case":"login","evidence":["shots/a.png","shots/b.png"],"result":"Pass"},
		{"case":"cart","evidence":["shots/b.png"],"result":"pass"},
		{"case":"pay","result":"Fail","reason":"card refused"}]`
	csvRows := "case,evidence,result,reason\nlogin,shots/a.png;shots/b.png,Pass,\ncart,shots/b.png,pass,\npay,,Fail,card refused\n"
	fromJSON, err := d.Check("cases", "cases.json", []byte(jsonRows), files, []string{"report"})
	if err != nil {
		t.Fatal(err)
	}
	fromCSV, err := d.Check("cases", "cases.csv", []byte(csvRows), files, []string{"Report"})
	if err != nil {
		t.Fatal(err)
	}
	if fromJSON.Drawn != fromCSV.Drawn {
		t.Errorf("JSON and CSV draw differently:\n%s\n---\n%s", fromJSON.Drawn, fromCSV.Drawn)
	}
	if first, _, _ := strings.Cut(fromJSON.Drawn, "\n"); first != "| case | evidence | result | reason |" {
		t.Errorf("header = %q", first)
	}
	if got := domain.WordCounts(fromJSON.Cases, caseWords); !strings.Contains(got, "1 Fail") || !strings.Contains(got, "2 Pass") {
		t.Errorf("counts = %q", got)
	}
	return fromJSON
}

func TestCheckCasesRoundTripsAnyCellText(t *testing.T) {
	d := declared(t, []domain.OutputDecl{{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
		{Name: "case", Type: domain.ColumnText},
		{Name: "result", Type: domain.ColumnChoice, Of: caseWords},
	}}}, "cases.result")
	cells := []string{
		"a | b", "`code` and ``", "line one\nline two\r\nthree", "  padded  ", "\ttab", "back\\slash \\|",
		"<br> &#32; &amp; <b>", "*star* _u_ [x](y) ~s~", "| Pass |", "#1. - + ! >",
	}
	results := []string{"PASS", "looks OFF", "fail", "bLoCkEd", "Pass", "pass", "Looks Off", "FAIL", "blocked", "Fail"}
	want := []string{"Pass", "Looks off", "Fail", "Blocked", "Pass", "Pass", "Looks off", "Fail", "Blocked", "Fail"}
	checked, err := d.Check("cases", "cases.json", []byte(casesJSON(cells, results)), files, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range checked.Cases {
		if r.Case != cells[i] || r.Result != want[i] {
			t.Errorf("row %d = %q %q, want %q %q", i+1, r.Case, r.Result, cells[i], want[i])
		}
	}
	back, ok := d.CheckCases([]domain.ResultVersion{{N: 1, Output: "cases", Summary: checked.Drawn}})
	if !ok || !reflect.DeepEqual(back, checked.Cases) {
		t.Errorf("read back\n%q\nwant\n%q\nfrom\n%s", back, checked.Cases, checked.Drawn)
	}
	if n := strings.Count(checked.Drawn, "\n"); n != len(cells)+1 {
		t.Errorf("drawn table has %d line breaks, want one line per row:\n%s", n, checked.Drawn)
	}
}

// casesJSON is a JSON list of rows, each a case and its result.
func casesJSON(cells, results []string) string {
	var b strings.Builder
	b.WriteString("[")
	for i := range cells {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"case":` + quoteJSON(cells[i]) + `,"result":` + quoteJSON(results[i]) + "}")
	}
	b.WriteString("]")
	return b.String()
}

func quoteJSON(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestDeclaredCheckRefusesOversizeTables(t *testing.T) {
	d := sectionThree(t)
	var rows []string
	for i := range domain.MaxTableRows + 1 {
		rows = append(rows, `{"case":"c`+strings.Repeat("x", i%3)+itoa(i)+`","result":"Fail"}`)
	}
	_, err := d.Check("cases", "cases.json", []byte("["+strings.Join(rows, ",")+"]"), files, []string{"report"})
	if !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), "cases.json has 1001 rows, more than 1000") {
		t.Errorf("1001 rows = %v", err)
	}
	long := strings.Repeat("y", 30000)
	_, err = d.Check("cases", "cases.json", []byte(`[{"case":"`+long+`1","result":"Fail"},{"case":"`+long+`2","result":"Fail"},{"case":"`+long+`3","result":"Fail"}]`), files, []string{"report"})
	if !errors.Is(err, domain.ErrBadOutput) || !strings.Contains(err.Error(), "over the 60000 moor keeps: publish fewer rows or shorter cells") {
		t.Errorf("a table drawn past the kept size = %v", err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var s string
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}
