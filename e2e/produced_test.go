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
	eventually(t, time.Minute, "the outputs on the Tasks page and the Summary", func() bool {
		return showsAll(pageHTML(t, pt, "/tasks"), chips) && showsAll(pageHTML(t, pt, "/tasks/"+id), items)
	})
}

func showsAll(page string, want []string) bool {
	for _, w := range want {
		if !strings.Contains(page, w) {
			return false
		}
	}
	return true
}
