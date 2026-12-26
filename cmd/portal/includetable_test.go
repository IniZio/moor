package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// shotsSpec is checksSpec with the shots of each case.
const shotsSpec = `name: "Checks"
on:
  workflow_dispatch:
prompt: Check the shop
outputs:
  report:
    type: page
  cases:
    type: table
    columns:
      case: {type: text, unique: true}
      shots: {type: files}
      result:
        type: choice
        of: {Pass: pass, Fail: fail}
      note: {type: text}
check:
  from: cases.result
`

// A report that includes the cases table is one publish that stores the report, drawn with the table in place, and the
// table as its own next version; each opens as a page with its pictures signed.
func TestAReportThatIncludesTheCasesTableOpensWithItDrawnAndMakesTheTablesVersion(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	ctx := context.Background()
	_, db := p.tasks()
	tk, err := db.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.OwnSpecFile(id), Base: tk.SpecVersion, Text: shotsSpec, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tk.SpecVersion++
	if _, err := db.Save(ctx, domain.TaskWrite{Task: tk}); err != nil {
		t.Fatal(err)
	}
	m.host.Put("/share/report/index.md", "# Checks\n\nThe shop was checked.\n\n![[cases]]\n")
	m.host.Put("/share/report/cases.json", `[{"case":"login","shots":["shots/a.png"],"result":"Pass"},{"case":"export","result":"Fail","note":"the file is empty"}]`)
	m.host.Put("/share/report/shots/a.png", "PNG one")
	got := p.do(folderReq(string(id), p.taskToken(string(id)), map[string]any{"path": "/share/report", "entry": "index.md", "line": "fail: the export is empty", "key": "k"}))
	got.has(t, http.StatusOK)
	versions, err := db.Versions(ctx, id)
	if err != nil || len(versions) != 2 || versions[0].Output != "report" || versions[1].Output != "cases" {
		t.Fatalf("versions %+v, %v; want the report then its table", versions, err)
	}
	if versions[1].Line != "2 cases · 1 Pass · 1 Fail" || strings.Contains(versions[0].Summary, "![[cases]]") || !strings.Contains(versions[0].Summary, "| login | ![](shots/a.png) | Pass |  |") {
		t.Errorf("the table's line %q, and the report keeps:\n%s", versions[1].Line, versions[0].Summary)
	}
	wantDrawnPages(t, p, string(id))
}

// wantDrawnPages checks the report of task id opens with its table drawn once in place and its picture signed, and the
// table's version opens drawn from cases.json.
func wantDrawnPages(t *testing.T, p *replica, id string) {
	t.Helper()
	page := p.do(get("Mia", "/results/"+id+"/1"))
	page.has(t, http.StatusOK, "The shop was checked.", "<th>case</th>", "2 cases · 1 Pass · 1 Fail", "the file is empty")
	if strings.Contains(page.body, "![[cases]]") || strings.Count(page.body, "2 cases ·") != 1 {
		t.Errorf("the report's page does not draw the table once in place:\n%s", page.body)
	}
	pics := wantAllSigned(t, page.body, id)
	if len(pics) != 1 || pics[0].Path != "/files/"+id+"/1/shots/a.png" {
		t.Fatalf("the report's page names %v", pics)
	}
	if pic := p.do(get("", pics[0].String())); pic.code != http.StatusOK || pic.body != "PNG one" {
		t.Errorf("the picture %d %q", pic.code, pic.body)
	}
	p.do(get("Mia", "/results/"+id+"/2")).has(t, http.StatusOK, "<th>case</th>", "Drawn from", "cases.json", "/files/"+id+"/2/shots/a.png")
}

// A check page made for people, index.html, with the report index.md beside it opens as the agent wrote it, while the
// text kept, which the comment and the report beside the page show, has the table drawn in place.
func TestAnHTMLCheckPageWithAnIncludingReportBesideItKeepsTheTableDrawn(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	ctx := context.Background()
	_, db := p.tasks()
	tk, err := db.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.OwnSpecFile(id), Base: tk.SpecVersion, Text: shotsSpec, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tk.SpecVersion++
	if _, err := db.Save(ctx, domain.TaskWrite{Task: tk}); err != nil {
		t.Fatal(err)
	}
	m.host.Put("/share/report/index.html", "<h1>Check page</h1>")
	m.host.Put("/share/report/index.md", "![[cases]]\n\nBuild aaaabbbb · [Technical log](log.md)\n")
	m.host.Put("/share/report/log.md", "# Log\n")
	m.host.Put("/share/report/cases.json", `[{"case":"login","shots":["shots/a.png"],"result":"Pass"},{"case":"export","result":"Fail","note":"the file is empty"}]`)
	m.host.Put("/share/report/shots/a.png", "PNG one")
	p.do(folderReq(string(id), p.taskToken(string(id)), map[string]any{"path": "/share/report", "line": "fail: the export is empty", "key": "k"})).has(t, http.StatusOK)
	versions, err := db.Versions(ctx, id)
	if err != nil || len(versions) != 2 || versions[0].Output != "report" || versions[1].Output != "cases" {
		t.Fatalf("versions %+v, %v; want the report then its table", versions, err)
	}
	if versions[0].Manifest.Entry != "index.html" || !strings.Contains(versions[0].Summary, "| login | ![](shots/a.png) | Pass |  |") || strings.Contains(versions[0].Summary, "![[cases]]") {
		t.Errorf("the report opens %s and keeps:\n%s", versions[0].Manifest.Entry, versions[0].Summary)
	}
	p.do(get("Mia", "/results/"+string(id)+"/1")).has(t, http.StatusOK, "<h1>Check page</h1>")
}

// declareShots makes shotsSpec the spec of task id.
func declareShots(t *testing.T, p *replica, id domain.TaskID) {
	t.Helper()
	ctx := context.Background()
	_, db := p.tasks()
	tk, err := db.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveTaskSpec(ctx, domain.TaskSpecWrite{File: domain.OwnSpecFile(id), Base: tk.SpecVersion, Text: shotsSpec, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	tk.SpecVersion++
	if _, err := db.Save(ctx, domain.TaskWrite{Task: tk}); err != nil {
		t.Fatal(err)
	}
}

// commentOf is the pull request comment a section of one saved task makes.
func commentOf(s domain.Section) string {
	return (&github.Adapter{}).Body(domain.Delivery{Ref: "example-org/shop-web#90", Sections: map[domain.SpecName]domain.Section{"Checks": s}})
}

// The pull request comment a report with an included table makes links the film in a files cell and the technical log
// at the foot through the portal's public address, which a publish stores in the version's address, so a person reading
// the comment can open both. Without an address the comment can name them only.
func TestTheCommentOfAReportThatIncludesTheCasesTableLinksItsFilmAndLog(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	declareShots(t, p, id)
	m.host.Put("/share/report/index.md", "# Checks\n\n![[cases]]\n\nBuild aaaabbbb · [Technical log](log.md)\n")
	m.host.Put("/share/report/log.md", "# Log\n")
	m.host.Put("/share/report/cases.json", `[{"case":"login","shots":["shots/a.png","shots/a.webm"],"result":"Pass"}]`)
	m.host.Put("/share/report/shots/a.png", "PNG one")
	m.host.Put("/share/report/shots/a.webm", "WEBM one")
	p.do(folderReq(string(id), p.taskToken(string(id)), map[string]any{"path": "/share/report", "entry": "index.md", "line": "pass", "key": "k"})).has(t, http.StatusOK)
	_, db := p.tasks()
	versions, err := db.Versions(context.Background(), id)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions %+v, %v; want the report then its table", versions, err)
	}
	v := versions[0]
	section := func(url string) domain.Section {
		return domain.Section{Task: id, Rev: "5f0e2b19c4d7", Version: 1, Line: v.Line, Summary: v.Summary, URL: url}
	}
	page := "http://" + p.addr + "/results/" + string(id) + "/1"
	if v.EntryURL != page {
		t.Fatalf("the publish stored the address %q, want %q", v.EntryURL, page)
	}
	got := commentOf(section(v.EntryURL))
	for _, want := range []string{"[a.webm](" + page + "/files/shots/a.webm)", "[Technical log](" + page + "/files/log.md)"} {
		if !strings.Contains(got, want) {
			t.Errorf("the comment lacks %s:\n%s", want, got)
		}
	}
	if bare := commentOf(section("/results/" + string(id) + "/1")); strings.Contains(bare, "/files/") || !strings.Contains(bare, "a.webm") {
		t.Errorf("with no public address the comment is not the names alone:\n%s", bare)
	}
}
