package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func reportFile(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// markdownCall runs publish with args and gives the body it posted, or nil when it posted nothing.
func markdownCall(t *testing.T, args ...string) (map[string]any, int, string) {
	t.Helper()
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&posted)
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 1, "url": "https://portal.example/results/7/1", "state": "done"})
	}))
	t.Cleanup(srv.Close)
	var out, errw bytes.Buffer
	code := run(args, env(srv), &out, &errw)
	return posted, code, errw.String()
}

func TestAMarkdownFileIsPostedAsTheReportAndWithNoSummaryIsItsOwn(t *testing.T) {
	file := reportFile(t, "report.md", "# Run\n\n| a | b |\n| --- | --- |\n| 1<br>2 | ok |\n")
	posted, code, errw := markdownCall(t, file, "--verdict", "ok")
	if code != 0 || posted == nil || posted["markdown"] != true || posted["summary"] != "" || posted["page"] != "# Run\n\n| a | b |\n| --- | --- |\n| 1<br>2 | ok |\n" {
		t.Fatalf("exit %d (%s), posted %v", code, errw, posted)
	}
	note := reportFile(t, "summary.md", "short")
	if posted, code, _ = markdownCall(t, file, "--verdict", "ok", "--summary", note); code != 0 || posted["summary"] != "short" || posted["markdown"] != true {
		t.Errorf("exit %d, posted %v", code, posted)
	}
	if posted, code, _ = markdownCall(t, reportFile(t, "page.html", "<p>x</p>"), "--verdict", "ok"); code != 0 || posted["markdown"] != nil {
		t.Errorf("an html page posted %v", posted)
	}
}

func TestAMarkdownReportOfAnySizeIsPostedAndOneWithBrokenFoldsIsRefusedInTheWordsOfAReport(t *testing.T) {
	long := reportFile(t, "long.md", strings.Repeat(strings.Repeat("a", 99)+"\n", 900))
	posted, code, errw := markdownCall(t, long, "--verdict", "ok")
	if code != 0 || posted == nil || posted["markdown"] != true || posted["summary"] != "" {
		t.Errorf("a report of 90000 bytes: exit %d, posted %v, %q", code, posted, errw)
	}
	posted, code, errw = markdownCall(t, reportFile(t, "folds.md", "<details>never closed"), "--verdict", "ok")
	if want := "folds.md: the report's folds are broken: <details> is never closed. Nothing was published"; code == 0 || posted != nil || !strings.Contains(errw, want) {
		t.Errorf("broken folds: exit %d, posted %v, %q, want it to say %q", code, posted, errw, want)
	}
}

// The agent reads this text, and a report is only ever a page to it: where else a report is shown is not its business.
func TestTheUsageSaysWhatPublishTakesAndNothingOfACommentOrAPullRequest(t *testing.T) {
	if bad := regexp.MustCompile("(?i)comment|pull request").FindAllString(usage, -1); len(bad) > 0 {
		t.Errorf("the usage mentions %q:\n%s", bad, usage)
	}
}
