package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// threeCases are the login, cart and pay cases as a cases.json holds them.
const threeCases = `[{"case":"login","evidence":["shots/a.png","shots/b.png"],"result":"Pass"},
	{"case":"cart","evidence":["shots/b.png"],"result":"pass"},
	{"case":"pay","result":"Fail","reason":"card refused"}]`

// folder is a publish's folder: the screenshots and the given files.
func folder(named map[string]string) (has func(string) bool, read func(string) ([]byte, error)) {
	has = func(p string) bool { _, ok := named[p]; return ok || files(p) }
	read = func(p string) ([]byte, error) {
		s, ok := named[p]
		if !ok {
			return nil, errors.New("no such file")
		}
		return []byte(s), nil
	}
	return has, read
}

const threeCasesDrawn = "| case | evidence | result | reason |\n| --- | --- | --- | --- |\n" +
	"| login | ![](shots/a.png) ![](shots/b.png) | Pass |  |\n| cart | ![](shots/b.png) | Pass |  |\n| pay |  | Fail | card refused |"

func TestExpandDrawsTheIncludedTableWithItsCounts(t *testing.T) {
	doc := "# Regression check\n\nThe login and the cart were tested.\n![[cases]]\nSee ![[cases]] for the rest.\n![[notes]]\n![[report]]\n\n```\n![[cases]]\n```"
	has, read := folder(map[string]string{"cases.json": threeCases})
	got, included, err := sectionThree(t).Expand(doc, has, read)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Regression check\n\nThe login and the cart were tested.\n\n3 cases · 2 Pass · 1 Fail\n\n" + threeCasesDrawn +
		"\n\nSee ![[cases]] for the rest.\n![[notes]]\n![[report]]\n\n```\n![[cases]]\n```"
	if got != want {
		t.Errorf("Expand gave\n%s\nwant\n%s", got, want)
	}
	if len(included) != 1 || included[0].Output != "cases" || included[0].Entry != "cases.json" || included[0].Drawn != threeCasesDrawn {
		t.Fatalf("included = %+v", included)
	}
	if c, ok := domain.CasesCheck(included[0].Cases); !ok || c != domain.CheckFailure {
		t.Errorf("the included rows check as %q %v, want a failure", c, ok)
	}

	plain, _, err := declared(t, casesDecl(), "").Expand("![[cases]]", has, read)
	if err != nil || plain != threeCasesDrawn {
		t.Errorf("a table the check does not follow gave %q, %v; want the table alone", plain, err)
	}
}

func TestExpandRefusesAnIncludeWithNoTableInTheFolder(t *testing.T) {
	d := sectionThree(t)
	has, read := folder(nil)
	_, _, err := d.Expand("# Report\n![[Cases]]", has, read)
	want := "the line ![[cases]] includes the table cases, but the folder holds neither cases.json nor cases.csv: put one of them beside the report and publish again"
	if !errors.Is(err, domain.ErrBadOutput) || err.Error() != want {
		t.Errorf("Expand = %v, want ErrBadOutput saying %q", err, want)
	}

	bad := `[{"case":"login","result":"Pass"}]`
	has, read = folder(map[string]string{"cases.json": bad})
	_, _, err = d.Expand("![[cases]]", has, read)
	_, alone := d.Check("cases", "cases.json", []byte(bad), has, []string{"report"})
	if !errors.Is(err, domain.ErrBadOutput) || alone == nil || err.Error() != alone.Error() {
		t.Errorf("an included table with a bad row = %v, want the refusal its own publish gets: %v", err, alone)
	}

	has, read = folder(map[string]string{"cases.csv": "case,evidence,result\nlogin,shots/a.png,Pass\n"})
	if _, included, err := d.Expand("![[cases]]", has, read); err != nil || len(included) != 1 || included[0].Entry != "cases.csv" {
		t.Errorf("a table in cases.csv = %+v, %v", included, err)
	}
}

func TestExpandCleansTheDocumentAsAReport(t *testing.T) {
	rows := `[{"case":"xss","result":"Fail","reason":"<img src=x onerror=alert(1)>"}]`
	has, read := folder(map[string]string{"cases.json": rows})
	got, _, err := sectionThree(t).Expand("<script>alert(1)</script>\n![[cases]]", has, read)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "<script") || strings.Contains(got, "<img") || !strings.Contains(got, "| xss |") {
		t.Errorf("Expand let markup into the page:\n%s", got)
	}
}
