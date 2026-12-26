package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestANamedOutputIsSentByItsNameAndAnsweredWithItsOwnVersion(t *testing.T) {
	var name string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		name = in.Name
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 3, "output": "cases", "rev": 2, "url": "https://portal.example/results/7/3", "state": "done"})
	}))
	t.Cleanup(srv.Close)
	var out, errw bytes.Buffer
	if code := run([]string{pageFile(t, "<p>x</p>"), "--verdict", "ok", "--name", "cases"}, env(srv), &out, &errw); code != 0 || name != "cases" {
		t.Fatalf("exit %d: %s, name sent %q", code, errw.String(), name)
	}
	if want := "published cases v2 (version 3 of the task)"; !strings.HasPrefix(out.String(), want) {
		t.Errorf("%q, want it to start %q", out.String(), want)
	}
	name = ""
	if code := run([]string{pageFile(t, "<p>x</p>"), "--verdict", "ok", "--name", "a/b"}, env(srv), &out, &errw); code != 2 || name != "" {
		t.Errorf("a bad name: exit %d, sent %q", code, name)
	}
}
