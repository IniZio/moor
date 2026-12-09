package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// folderPortal answers every call with the status and keeps the JSON each one sent.
func folderPortal(t *testing.T, status int) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		calls = append(calls, in)
		if status != http.StatusOK {
			http.Error(w, "/share/report holds no index.html: name the page to open as entry, a path inside the folder", status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 3, "url": "https://portal.example/results/7/3", "state": "running"})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// reportFolder is a folder of a page, a summary and a picture.
func reportFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "report")
	for name, body := range map[string]string{"page.html": "<h1>Run</h1>", "summary.md": "pass\n\n![a](shots/a.png)\n", "shots/a.png": "PNG"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPublishAFolderSendsItsPathAndNotItsFiles(t *testing.T) {
	srv, calls := folderPortal(t, http.StatusOK)
	dir := reportFolder(t)
	var out, errw bytes.Buffer
	code := run([]string{dir, "--entry", "page.html", "--verdict", "pass: 3 passed", "--summary", filepath.Join(dir, "summary.md")}, env(srv), &out, &errw)
	if code != 0 || !strings.Contains(out.String(), "published v3, the task is running: https://portal.example/results/7/3") {
		t.Fatalf("exit %d, out %q, err %q", code, out.String(), errw.String())
	}
	call := (*calls)[0]
	if call["path"] != dir || call["entry"] != "page.html" || call["line"] != "pass: 3 passed" || call["summary"] != "pass\n\n![a](shots/a.png)\n" || call["key"] == "" {
		t.Errorf("the call was %v", call)
	}
	if _, has := call["page"]; has {
		t.Errorf("a folder publish sent a page: %v", call)
	}
}

func TestPublishAFolderWithNoEntryLeavesItToThePortal(t *testing.T) {
	srv, calls := folderPortal(t, http.StatusOK)
	dir := reportFolder(t)
	var out, errw bytes.Buffer
	if code := run([]string{dir, "--verdict", "ok"}, env(srv), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if call := (*calls)[0]; call["path"] != dir || call["entry"] != nil {
		t.Errorf("the call was %v", call)
	}
}

func TestPublishAFolderTakesWithdrawalsToo(t *testing.T) {
	srv, calls := folderPortal(t, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run([]string{reportFolder(t), "--verdict", "ok", "--withdraw", "1", "--reason", "showed a token"}, env(srv), &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if call := (*calls)[0]; call["withdraw"] == nil {
		t.Errorf("the call was %v", call)
	}
}

func TestPublishAFolderGivesTheReasonThePortalRefusedItInPlainWords(t *testing.T) {
	srv, calls := folderPortal(t, http.StatusConflict)
	var out, errw bytes.Buffer
	code := run([]string{reportFolder(t), "--verdict", "ok"}, env(srv), &out, &errw)
	if want := "/share/report holds no index.html: name the page to open as entry, a path inside the folder"; code != 1 || !strings.Contains(errw.String(), want) || len(*calls) != 1 {
		t.Errorf("exit %d, err %q after %d calls, want %q once", code, errw.String(), len(*calls), want)
	}
}

func TestPublishNamesAnEntryOnlyForAFolder(t *testing.T) {
	srv, calls := folderPortal(t, http.StatusOK)
	var out, errw bytes.Buffer
	code := run([]string{pageFile(t, "<p>x</p>"), "--entry", "page.html", "--verdict", "ok"}, env(srv), &out, &errw)
	if want := "--entry names the page to open in a folder"; code != 2 || !strings.Contains(errw.String(), want) || len(*calls) != 0 {
		t.Errorf("exit %d, err %q after %d calls, want %q", code, errw.String(), len(*calls), want)
	}
}

func TestPublishAFileStaysAnInlinePage(t *testing.T) {
	srv, s := portal(t, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run([]string{pageFile(t, "<p>x</p>"), "--verdict", "ok"}, env(srv), &out, &errw); code != 0 || s.pages[0] != "<p>x</p>" {
		t.Errorf("exit %d, pages %v, err %s", code, s.pages, errw.String())
	}
}

func TestPublishSaysTheUsageForAFolderToo(t *testing.T) {
	srv, _ := folderPortal(t, http.StatusOK)
	var out, errw bytes.Buffer
	if code := run([]string{"--verdict", "ok"}, env(srv), &out, &errw); code != 2 || !strings.Contains(errw.String(), "<page.html | folder>") || !strings.Contains(errw.String(), "pictures") {
		t.Errorf("exit %d, err %q", code, errw.String())
	}
}
