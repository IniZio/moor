package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// pageHTML reads a page of the portal as Mia.
func pageHTML(t *testing.T, pt *portal, path string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+pt.addr+path, nil)
	must(t, err)
	req.Header.Set(userHeader, "Mia")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// producedShown waits for the task's row on the Tasks page to show each chip and its Summary to name each item.
func producedShown(t *testing.T, pt *portal, id string, chips, items []string) {
	t.Helper()
	var row, summary string
	shows := func(page string, want []string) bool {
		for _, w := range want {
			if !strings.Contains(page, w) {
				return false
			}
		}
		return true
	}
	ok := false
	deadline := time.Now().Add(time.Minute)
	for !ok && time.Now().Before(deadline) {
		row, summary = pageHTML(t, pt, "/tasks"), pageHTML(t, pt, "/tasks/"+id)
		ok = shows(row, chips) && shows(summary, items)
		if !ok {
			time.Sleep(500 * time.Millisecond)
		}
	}
	if !ok {
		t.Errorf("the Tasks page wants %q and the Summary %q:\n%s\n%s", chips, items, row, summary)
	}
}
