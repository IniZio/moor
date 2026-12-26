package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// casesTable declares one output, cases, a table of a case and its result in the default words.
func casesTable(t *testing.T) domain.Declared {
	t.Helper()
	d, errs := domain.DeclareOutputs([]domain.OutputDecl{{Name: "cases", Type: domain.OutputTable, Columns: []domain.ColumnDecl{
		{Name: "case", Type: domain.ColumnText, Unique: true},
		{Name: "result", Type: domain.ColumnChoice, Of: domain.DefaultResultWords},
	}}}, "cases.result")
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return d
}

// A table's version opens as the table moor drew from its data, at the address the run page frames and the publish
// gives, with the data it was drawn from one link away.
func TestATablesVersionOpensAsItsDrawnTableWithItsDataOneLinkAway(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	const data = `[{"case":"login","result":"Pass"},{"case":"export","result":"Fail"}]`
	r.publishWith(id, []file{{"cases.json", "application/json", data}}, func(in *task.PublishInput) {
		in.Output, in.Declared = "cases", casesTable(t)
	})
	page := r.page(id, "1")
	page.has(t, http.StatusOK, "<table>", "<td>login</td>", "<td>export</td>")
	if strings.Contains(page.body, `"case":"login"`) {
		t.Errorf("the version opens as its raw data:\n%s", page.body)
	}
	var raw *url.URL
	for _, a := range addresses(page.body) {
		if u, err := url.Parse(a); err == nil && u.Path == "/files/"+id+"/1/cases.json" && u.Query().Get("sig") != "" {
			raw = u
		}
	}
	if raw == nil {
		t.Fatalf("the drawn table links no signed address of cases.json:\n%s", page.body)
	}
	if got := r.anon(raw); got.code != http.StatusOK || got.body != data {
		t.Errorf("the data link gives %d %q, want the data as published", got.code, got.body)
	}
}

// A task that declares nothing opens as before: a file at its own signed address, and a markdown report drawn from
// its file.
func TestAFileOrAReportOfATaskThatDeclaresNothingOpensAsBefore(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	r.publishWith(id, []file{{"cases.json", "application/json", `[{"case":"login"}]`}}, func(in *task.PublishInput) { in.Summary = "One case." })
	got := r.page(id, "1")
	if got.code != http.StatusSeeOther || !strings.HasPrefix(got.header.Get("Location"), "/files/"+id+"/1/cases.json?") {
		t.Errorf("a plain file opens %d %q, want a redirect to its signed address", got.code, got.header.Get("Location"))
	}
	const report = "# Run\n\nAll good.\n"
	r.publishWith(id, []file{{"report.md", "text/markdown; charset=utf-8", report}}, func(in *task.PublishInput) {
		in.Summary, in.Report = report, true
	})
	r.page(id, "2").has(t, http.StatusOK, "<h1 id=\"run\">Run</h1>", "All good.")
}
