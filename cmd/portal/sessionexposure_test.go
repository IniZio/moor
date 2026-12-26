package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const sessionSecret = "SECRET tool output the agent saw"

// saveSession puts a saved session file of task id into the blob store the way a runner does, through a presigned PUT.
func (r filesRig) saveSession(id, path, body string) {
	r.t.Helper()
	sum := domain.BlobSum(sha256.Sum256([]byte(body)))
	up, err := r.blobs.PresignPut(context.Background(), domain.SessionBlobKey(domain.TaskID(id), path), int64(len(body)), sum, time.Minute)
	if err != nil {
		r.t.Fatal(err)
	}
	put, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, up.URL, strings.NewReader(body))
	for k, v := range up.Header {
		put.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(put)
	if err != nil || res.StatusCode != http.StatusOK {
		r.t.Fatalf("save the session file %s: %v %v", path, res, err)
	}
	_ = res.Body.Close()
}

type exposure struct {
	t         *testing.T
	r         filesRig
	tokens    tokens
	id, other string
}

func (e exposure) sign(task, name string) string {
	exp, sig := e.tokens.signFile(domain.TaskID(task), 1, name, time.Now().Add(time.Hour))
	return url.Values{"exp": {exp}, "sig": {sig}}.Encode()
}

func (e exposure) wantNotFound(label string, q req) {
	e.t.Helper()
	got := e.r.do(q)
	if got.code != http.StatusNotFound || strings.Contains(got.body, sessionSecret) {
		e.t.Errorf("%s: status %d, want 404, body %q", label, got.code, got.body)
	}
}

func (e exposure) tryPaths() {
	e.t.Helper()
	for _, esc := range []string{
		"sessions/" + e.other + "/abc.log", "../sessions/" + e.id + "/abc.log", "%2e%2e/sessions/" + e.id + "/abc.log",
		"..%2Fsessions%2F" + e.id + "%2Fabc.log", "results/../sessions/" + e.id + "/abc.log", "sessions/", "sessions", "../" + e.other + "/abc.log",
		"abc.log/", "./abc.log", "shots/../abc.log",
	} {
		name, err := url.PathUnescape(esc)
		if err != nil {
			e.t.Fatal(err)
		}
		e.wantNotFound("open "+esc, get("Mia", "/results/"+e.id+"/1/files/"+esc))
		e.wantNotFound("signed "+esc, get("", "/files/"+e.id+"/1/"+esc+"?"+e.sign(e.id, name)))
	}
}

func (e exposure) tryTasks() {
	e.t.Helper()
	for _, esc := range []string{"..%2Fsessions%2F" + e.id, "sessions%2F" + e.id, "sessions", e.id + "%2F..%2Fsessions%2F" + e.id, "%2e%2e%2Fsessions%2F" + e.other} {
		task, _ := url.PathUnescape(esc)
		e.wantNotFound("task "+esc, get("Mia", "/results/"+esc+"/1/files/abc.log"))
		e.wantNotFound("signed task "+esc, get("", "/files/"+esc+"/1/abc.log?"+e.sign(esc, "abc.log")))
		if got := e.r.do(get("", "/files/"+esc+"/1/abc.log?"+e.sign(task, "abc.log"))); got.code == http.StatusOK || strings.Contains(got.body, sessionSecret) {
			e.t.Errorf("signed decoded task %s: status %d, body %q", esc, got.code, got.body)
		}
	}
}

func TestNoPortalRouteReadsATasksSavedSessionByACraftedPathOrTaskNumber(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id, other := runningPlain(t, r.app, ""), runningPlain(t, r.app, "")
	r.publish(id, "d1", []file{
		{"index.html", "text/html; charset=utf-8", "<h1>Run</h1>"},
		{"abc.log", "text/plain", "published abc"},
		{"sessions/" + id + "/abc.log", "text/plain", "published under a sessions path"},
	})
	r.saveSession(id, "abc.log", sessionSecret)
	r.saveSession(other, "abc.log", sessionSecret)
	e := exposure{t: t, r: r, tokens: newTokens(r.key), id: id, other: other}
	e.tryPaths()
	e.tryTasks()
	for path, want := range map[string]string{"abc.log": "published abc", "sessions/" + id + "/abc.log": "published under a sessions path"} {
		if got := r.anon(r.signed(id, "1", path)); got.code != http.StatusOK || got.body != want {
			t.Errorf("the published %s: %d %q, want %q", path, got.code, got.body, want)
		}
	}
	bad := domain.ResultManifest{Entry: "index.html", Files: []domain.ResultFile{{Path: "../sessions/" + id + "/abc.log", ContentType: "text/plain"}, {Path: "index.html", ContentType: "text/html"}}}
	if err := bad.Check(); err == nil {
		t.Error("a manifest naming ../sessions/... passes its check")
	}
}
