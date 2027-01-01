package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var (
	downloadLink = regexp.MustCompile(`<a\b[^>]*\sdownload[\s=>][^>]*>`)
	postForm     = regexp.MustCompile(`<form\b[^>]*\smethod="post"[^>]*>`)
	htmxRequest  = regexp.MustCompile(`\shx-(get|post|put|patch|delete)=`)
)

// unboostedOptOuts lists the tags of html that hx-boost on the body would take over but must not: a download link
// would be fetched by script and a plain POST form answers with a redirect or a file, neither of which is a page to swap.
func unboostedOptOuts(html string) []string {
	var bad []string
	for _, tag := range downloadLink.FindAllString(html, -1) {
		if !strings.Contains(tag, `hx-boost="false"`) {
			bad = append(bad, tag)
		}
	}
	for _, tag := range postForm.FindAllString(html, -1) {
		if !strings.Contains(tag, `hx-boost="false"`) && !htmxRequest.MatchString(tag) {
			bad = append(bad, tag)
		}
	}
	return bad
}

func TestTheCheckForBoostOptOutsFlagsADownloadLinkAndAPlainPostForm(t *testing.T) {
	t.Parallel()
	got := unboostedOptOuts(`<a class="os-button" href="/f" download="a.csv">Download</a><form method="post" action="/signout"></form>` +
		`<a href="/f" download="a.csv" hx-boost="false">ok</a><form method="post" action="/x" hx-boost="false"></form><form hx-post="/x" method="post"></form><form method="get"></form>`)
	if len(got) != 2 {
		t.Errorf("flagged %d tags, want the bare download link and the bare post form: %q", len(got), got)
	}
}

func TestEveryDownloadLinkAndPlainPostFormOfASignedInPageOptsOutOfBoost(t *testing.T) {
	t.Parallel()
	deps, _ := watchDeps()
	pages := map[string]string{
		"the rail":       htmlOf(t, rail(page{Person: "Mia", Name: "Mia", SignOut: true}, "tasks")),
		"the outputs":    renderText(t, resultPane(severalOutputs())),
		"the saved task": renderText(t, savedActions(savedPageView{PauseHref: "/task-specs/dependency-check/pause"})),
		"the approval":   renderText(t, approvalButtons("ABCD-EFGH")),
	}
	for _, path := range []string{"/tasks", "/repos", "/task-specs"} {
		code, body := pageAt(t, deps, path)
		if code != http.StatusOK {
			t.Fatalf("%s answered %d, so this test does not read it", path, code)
		}
		pages[path] = body
	}
	for name, html := range pages {
		for _, tag := range unboostedOptOuts(html) {
			t.Errorf("%s has %s, which boost would take over: add hx-boost=\"false\" to the tag (or hx-post/hx-get when a script answers it).", name, tag)
		}
	}
}
