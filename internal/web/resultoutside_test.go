package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A result page the portal serves is its path, or that path under the portal's public URL, as a publish records it.
// Anything else, another site or another task's page, is outside moor.
func TestOnlyTheTasksOwnResultPagesAreThePortals(t *testing.T) {
	const public = "https://portal.example.com"
	for addr, own := range map[string]bool{
		"/results/7/1":                                     true,
		"/results/7/2/files/index.html":                    true,
		"https://portal.example.com/results/7/3":           true,
		"https://results.example/7/v1":                     false,
		"https://portal.example.com.evil.test/results/7/1": false,
		"https://portal.example.com/results/70/1":          false,
		"/results/8/1":                                     false,
		"https://portal.example.com/tasks/7":               false,
		"":                                                 false,
	} {
		if got := ownResultPage(addr, public, "7"); got != own {
			t.Errorf("ownResultPage(%q) = %v, want %v", addr, got, own)
		}
	}
	if ownResultPage("https://portal.example.com/results/7/1", "", "7") {
		t.Error("with no public URL an absolute address is taken for the portal's")
	}
}

func TestAResultOutsideMoorIsNamedWithALinkAndNotFramed(t *testing.T) {
	const addr = "https://results.example/9/v2"
	v := runView{Row: rowView{ID: "9"}, Outputs: oneOutput(resultView{Name: "v2", At: "07:54", URL: addr})}
	html := renderOf(t, resultPane(v))
	const stage = `<div class="os-stage mo-stage" data-measure="page"><div class="os-stage-sheet mo-sheet" id="result-sheet">`
	for _, want := range []string{
		stage,
		`<div class="mo-result"><div class="os-empty-state">`,
		`data-glyph="external-link"`,
		`<h3 class="os-empty-state-title">The result is on another site.</h3>`,
		`<p class="os-empty-state-text">The agent published it outside moor, so it opens in a tab of its own.</p>`,
		`<code class="os-text" data-wrap="anywhere">` + addr + `</code>`,
		`<a class="os-button" data-variant="default" data-size="md" href="` + addr + `" target="_blank" rel="noopener noreferrer">Open in a new tab</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the pane lacks %s:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<iframe") || strings.Contains(html, "data-frame") {
		t.Errorf("a result outside moor is framed:\n%s", html)
	}
	v.result().URL, v.result().Own = "/results/9/2", true
	own := renderOf(t, resultPane(v))
	if !strings.Contains(own, `<iframe class="mo-result-frame"`) || strings.Contains(own, "os-empty-state") || !strings.HasPrefix(own, `<div class="os-stage mo-stage" data-measure="page"><div class="os-stage-sheet mo-sheet" id="result-sheet" data-frame>`) {
		t.Errorf("the portal's own result page is not framed:\n%s", own)
	}
}

func TestAPublishedResultIsTheTasksOwnUnderThePublicURL(t *testing.T) {
	task := taskIn("142", domain.Done)
	s := new(script).setUp()
	s.add(0, domain.KindPublished, domain.PublishedData{Version: 1, Line: "ok", EntryURL: "https://portal.example.com/results/142/1"})
	if v := buildRunWith(task, s.rows, start, runLinks{public: "https://portal.example.com"}); v.result() == nil || !v.result().Own {
		t.Errorf("the result %+v is not the portal's own", v.result())
	}
	if v := buildRunWith(task, s.rows, start, runLinks{public: "https://other.example.com"}); v.result() == nil || v.result().Own {
		t.Errorf("the result %+v under another public URL is taken for the portal's own", v.result())
	}
}
