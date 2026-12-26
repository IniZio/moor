package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A cell that reads like markup shows on the report's page as the person wrote it, never as a tag.
func TestAnIncludedCellThatReadsLikeMarkupShowsAsWritten(t *testing.T) {
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{
		{Name: "report", Type: domain.OutputPage},
		{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
			{Name: "Case", Type: domain.ColumnText}, {Name: "Expected", Type: domain.ColumnText},
		}},
	}, "")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	rows := `[{"Case":"7-A","Expected":"Markup like <b> | stays text"},{"Case":"7-B","Expected":"A <script>alert(1)</script> tag"},{"Case":"7-C","Expected":"a ` + "`" + ` backtick"}]`
	has := func(p string) bool { return p == "cases.json" }
	doc, _, err := d.Expand("![[cases]]", has, func(string) ([]byte, error) { return []byte(rows), nil })
	if err != nil {
		t.Fatal(err)
	}
	page := string(reportHTML([]byte(doc), nil))
	for _, want := range []string{"Markup like &lt;b&gt; | stays text", "A &lt;script&gt;alert(1)&lt;/script&gt; tag", "a \x60 backtick"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<script") || strings.Contains(page, "<b>") {
		t.Errorf("the page holds a tag from a cell:\n%s", page)
	}
}
