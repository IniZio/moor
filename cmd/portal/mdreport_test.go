package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// mdReport is a report with what the agents' tables hold: a header row, a line break and a picture in a cell.
const mdReport = "# Checkout\n\n| # | Expected | Steps | Before | After | Result |\n| --- | --- | --- | --- | --- | --- |\n" +
	"| 1 | Cart total shows | Open cart<br>Add item | ![before](shots/a.png) | ![after](shots/b.png) | pass |\n\n" +
	"<details>\n<summary>Logs</summary>\n\nall green\n\n</details>\n\n<script>document.title = 'x'</script>\n"

// markdownReq is the publish command's request for a markdown report: the page is the markdown, flagged as such.
func markdownReq(id, token, key, summary, report string) req {
	call := map[string]any{"line": "pass: 1 passed", "page": report, "key": key, "markdown": true}
	if summary != "" {
		call["summary"] = summary
	}
	return folderReq(id, token, call)
}

func TestAMarkdownReportIsServedAsAStyledPageUnderTheSameSandboxAsAnHTMLPage(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	a.do(markdownReq(id, a.taskToken(id), "k1", "", mdReport)).has(t, http.StatusOK)
	res := a.do(get("Mia", "/results/"+id+"/1"))
	res.has(t, http.StatusOK)
	for _, want := range []string{"<style>", "prefers-color-scheme", "<table>", "<th>Expected</th>", "Open cart<br>Add item", `<img src="shots/a.png" alt="before">`, "<details>", "<h1 id=\"checkout\">Checkout</h1>"} {
		if !strings.Contains(res.body, want) {
			t.Errorf("the page lacks %s:\n%s", want, res.body)
		}
	}
	csp := res.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "allow-same-origin") || !strings.HasPrefix(res.header.Get("Content-Type"), "text/html") {
		t.Errorf("headers %v", res.header)
	}
	a.do(publishReq(id, a.taskToken(id), "k2", "ok", "<p>x</p>")).has(t, http.StatusOK)
	if other := a.do(get("Mia", "/results/"+id+"/2")); other.header.Get("Content-Security-Policy") != csp {
		t.Errorf("the HTML page is served under %q, the report under %q", other.header.Get("Content-Security-Policy"), csp)
	}
}

func TestAMarkdownReportWithNoSummaryIsItsOwnCleanedSummary(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	a.do(markdownReq(id, a.taskToken(id), "k1", "", mdReport)).has(t, http.StatusOK)
	_, db := a.tasks()
	versions, err := db.Versions(context.Background(), domain.TaskID(id))
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions %v, %v", versions, err)
	}
	want, err := domain.CleanReport(mdReport)
	if err != nil || versions[0].Summary != want || !strings.Contains(want, "<br>") || strings.Contains(want, "<script>") {
		t.Errorf("summary %q, want the cleaned report %q (%v)", versions[0].Summary, want, err)
	}
}

// A report whose case table is wrong is refused with the row and the rule, so the agent fixes it in the same run, and
// the fixed one shows the counts line on its page and in the text kept for the comment.
func TestAReportWithAWrongCaseTableIsRefusedAndTheFixedOneIsCounted(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	table := "## Cart\n\n| Case | Steps | Result |\n| --- | --- | --- |\n| `cart-total` | Open cart | ✅ Pass |\n| `cart-empty` | Empty it | WORD |\n"
	a.do(markdownReq(id, a.taskToken(id), "k1", "", strings.Replace(table, "WORD", "Passed", 1))).has(t, http.StatusBadRequest,
		"case `cart-empty` (row 2 of the case table under \"Cart\") has the result \"Passed\", which is not one of this task's result words: write one of Pass, Fail, Looks off, Blocked, Skipped")
	_, db := a.tasks()
	if versions, _ := db.Versions(context.Background(), domain.TaskID(id)); len(versions) != 0 {
		t.Fatalf("a refused report made %d versions", len(versions))
	}
	a.do(markdownReq(id, a.taskToken(id), "k2", "", strings.Replace(table, "WORD", "❌ **Fail**", 1))).has(t, http.StatusOK)
	const counts = "2 cases · 1 Pass · 1 Fail"
	a.do(get("Mia", "/results/"+id+"/1")).has(t, http.StatusOK, "<p>"+counts+"</p>")
	if versions, err := db.Versions(context.Background(), domain.TaskID(id)); err != nil || len(versions) != 1 || !strings.HasPrefix(versions[0].Summary, counts+"\n\n## Cart") {
		t.Errorf("versions %+v, %v", versions, err)
	}
}

func TestAMarkdownReportIsAcceptedAtAnySizeAndASummaryBesideAnHTMLPageStopsAtSixThousand(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	token := a.taskToken(id)
	report := strings.Repeat(strings.Repeat("a", 99)+"\n", 900)
	a.do(markdownReq(id, token, "k1", "", report)).has(t, http.StatusOK)
	_, db := a.tasks()
	versions, err := db.Versions(context.Background(), domain.TaskID(id))
	if err != nil || len(versions) != 1 || !cutAtALine(report, versions[0].Summary) {
		t.Errorf("versions %d, %v: the kept text is the report cut to the bound at a whole line", len(versions), err)
	}
	a.do(markdownReq(id, token, "k2", "", "<details>never closed")).has(t, http.StatusBadRequest, "the report: the report's folds are broken: <details> is never closed")
	beside := func(summary string) req {
		body, _ := json.Marshal(map[string]any{"line": "ok", "page": "<p>x</p>", "summary": summary, "key": "k3"})
		return req{method: http.MethodPost, path: "/internal/tasks/" + id + "/results", json: true, body: string(body), headers: map[string]string{"Authorization": "Bearer " + token}}
	}
	a.do(beside(strings.Repeat("a", domain.MaxSummaryBytes+1))).has(t, http.StatusBadRequest, "over the cap of 6000")
	a.do(beside(strings.Repeat("a", domain.MaxSummaryBytes))).has(t, http.StatusOK)
	a.do(markdownReq(id, token, "k4", strings.Repeat("a", domain.MaxSummaryBytes+1), "# r")).has(t, http.StatusBadRequest, "over the cap of 6000")
}

func TestAFolderWithAMarkdownEntryIsServedDrawnWithItsPicturesSigned(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	m.host.Put("/share/report/report.md", mdReport)
	m.host.Put("/share/report/shots/a.png", "PNG one")
	m.host.Put("/share/report/shots/b.png", "PNG two")
	got := p.do(folderReq(string(id), p.taskToken(string(id)), map[string]any{"path": "/share/report", "entry": "report.md", "line": "ok", "key": "k"}))
	got.has(t, http.StatusOK)
	p.do(get("", "/results/"+string(id)+"/1")).has(t, http.StatusUnauthorized)
	page := p.do(get("Mia", "/results/"+string(id)+"/1"))
	page.has(t, http.StatusOK)
	if !strings.HasPrefix(page.header.Get("Content-Type"), "text/html") || !strings.Contains(page.body, "<th>Result</th>") || !strings.Contains(page.body, "<style>") || strings.Contains(page.body, "| --- |") {
		t.Errorf("the entry is not drawn: %v\n%s", page.header, page.body)
	}
	pics := wantAllSigned(t, page.body, string(id))
	if len(pics) != 2 || pics[0].Path != "/files/"+string(id)+"/1/shots/a.png" {
		t.Fatalf("the page names %v", pics)
	}
	pic := p.do(get("", pics[0].String()))
	if pic.code != http.StatusOK || pic.body != "PNG one" || pic.header.Get("Content-Security-Policy") != page.header.Get("Content-Security-Policy") {
		t.Errorf("the picture %d %q under %q", pic.code, pic.body, pic.header.Get("Content-Security-Policy"))
	}
	_, db := p.tasks()
	versions, err := db.Versions(context.Background(), id)
	want, _ := domain.CleanReport(mdReport)
	if err != nil || len(versions) != 1 || versions[0].Summary != want || !strings.Contains(want, "![before](shots/a.png)") {
		t.Errorf("versions %v, %v; want the summary %q", versions, err, want)
	}
}

// A page made for people opens as the result, while the comment and the counts read the report beside it.
func TestAnHTMLPageWithAReportBesideItOpensAndKeepsTheReportsText(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	table := func(word string) string {
		return "| Case | After | Result |\n| --- | --- | --- |\n| cart-total | ![after](shots/a.png) | " + word + " |\n" + strings.Repeat("a line past the cap of a summary\n", 300)
	}
	m.host.Put("/share/report/index.html", "<h1>Seen by people</h1>")
	m.host.Put("/share/report/shots/a.png", "PNG one")
	publish := func(more map[string]any) reply {
		call := map[string]any{"path": "/share/report", "line": "ok"}
		maps.Copy(call, more)
		return p.do(folderReq(string(id), p.taskToken(string(id)), call))
	}
	m.host.Put("/share/report/index.md", table("Passed"))
	publish(map[string]any{"key": "k1"}).has(t, http.StatusBadRequest, "has the result \"Passed\"")
	m.host.Put("/share/report/index.md", strings.Replace(table("✅ Pass"), "a.png", "gone.png", 1))
	publish(map[string]any{"key": "k2"}).has(t, http.StatusConflict, "index.md shows shots/gone.png, not among the published files")
	m.host.Put("/share/report/index.md", table("✅ Pass"))
	publish(map[string]any{"key": "k3"}).has(t, http.StatusOK)
	publish(map[string]any{"key": "k4", "summary": "Its own words."}).has(t, http.StatusOK)
	p.do(get("Mia", "/results/"+string(id)+"/1")).has(t, http.StatusOK, "<h1>Seen by people</h1>")
	_, db := p.tasks()
	versions, err := db.Versions(context.Background(), id)
	if err != nil || len(versions) != 2 || !strings.HasPrefix(versions[0].Summary, "1 case · 1 Pass\n\n| Case |") || versions[1].Summary != "Its own words." {
		t.Errorf("versions %+v, %v", versions, err)
	}
}

func TestAFileOfAVersionOpensForASignedInPersonAtItsSignedAddress(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	m.host.Put("/share/report/report.md", "# R\n\n[Technical log](log.md)\n")
	m.host.Put("/share/report/log.md", "# Log")
	m.host.Put("/share/report/shots/my é.webm", "VIDEO")
	p.do(folderReq(string(id), p.taskToken(string(id)), map[string]any{"path": "/share/report", "entry": "report.md", "line": "ok", "key": "k"})).has(t, http.StatusOK)
	base := "/results/" + string(id) + "/1/files/"
	p.do(get("", base+"log.md")).has(t, http.StatusUnauthorized)
	p.do(get("Mia", base+"nope.md")).has(t, http.StatusNotFound)
	p.do(get("Mia", base+"..%2Freport.md")).has(t, http.StatusNotFound)
	open := p.do(get("Mia", base+"shots/my%20%C3%A9.webm"))
	loc := open.header.Get("Location")
	if open.code != http.StatusSeeOther || !strings.HasPrefix(loc, "/files/"+string(id)+"/1/shots/my%20%C3%A9.webm?exp=") {
		t.Fatalf("the file opens %d %s", open.code, loc)
	}
	if got := p.do(get("", loc)); got.code != http.StatusOK || got.body != "VIDEO" {
		t.Errorf("the signed address gives %d %q", got.code, got.body)
	}
	log := p.do(get("", p.do(get("Mia", base+"log.md")).header.Get("Location")))
	if !strings.Contains(log.body, "<h1") || !strings.Contains(log.body, "<style>") {
		t.Errorf("log.md is not drawn like the report:\n%s", log.body)
	}
	_, db := p.tasks()
	versions, err := db.Versions(context.Background(), id)
	if err != nil || len(versions) != 1 || !strings.Contains(versions[0].Summary, "[Technical log](log.md)") {
		t.Errorf("versions %v, %v", versions, err)
	}
}

func TestAFolderOfOneMarkdownFileOpensItAndAReportOfAnySizeIsPublished(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	token := p.taskToken(string(id))
	m.host.Put("/share/one/notes.md", "# Notes")
	big := strings.Repeat(strings.Repeat("a", 99)+"\n", 900)
	m.host.Put("/share/big/report.md", big)
	m.host.Put("/share/fold/report.md", "<details>never closed")
	m.host.Put("/share/huge/report.md", strings.Repeat("a", 5<<20))
	p.do(folderReq(string(id), token, map[string]any{"path": "/share/one", "line": "ok", "key": "k1"})).has(t, http.StatusOK)
	p.do(get("Mia", "/results/"+string(id)+"/1")).has(t, http.StatusOK, "<h1 id=\"notes\">Notes</h1>")
	p.do(folderReq(string(id), token, map[string]any{"path": "/share/big", "line": "ok", "key": "k2"})).has(t, http.StatusOK)
	p.do(folderReq(string(id), token, map[string]any{"path": "/share/fold", "line": "ok", "key": "k3"})).has(t, http.StatusConflict, "report.md: the report's folds are broken: <details> is never closed")
	// A markdown file over what the portal draws is served as the text it is, so it is no report and keeps no text.
	p.do(folderReq(string(id), token, map[string]any{"path": "/share/huge", "line": "ok", "key": "k4"})).has(t, http.StatusOK)
	_, db := p.tasks()
	versions, err := db.Versions(context.Background(), id)
	if err != nil || len(versions) != 3 || !cutAtALine(big, versions[1].Summary) || versions[2].Summary != "" {
		t.Errorf("versions %v, %v: want the report cut to the bound at a whole line and nothing kept of the huge file", versions, err)
	}
}

// cutAtALine says kept is at most the bound and, before the one line that says the rest is left out, ends on a whole
// line of report.
func cutAtALine(report, kept string) bool {
	text, notice, cut := strings.Cut(kept, "\n\nThe rest of this report is left out")
	return cut && utf8.RuneCountInString(kept) <= domain.MaxKeptReportChars && strings.Count(notice, "The rest") == 0 && strings.HasPrefix(report, text+"\n")
}
