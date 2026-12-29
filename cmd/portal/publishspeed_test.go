package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
)

// slowFront passes requests on to a server after a delay, as a network does, and counts each kind of them.
type slowFront struct {
	url string

	mu        sync.Mutex
	sent, now map[string]int
	peak      map[string]int
	failed    []string
}

// frontAnswer keeps the status the server behind a front answered.
type frontAnswer struct {
	http.ResponseWriter
	code int
}

func (a *frontAnswer) WriteHeader(code int) {
	a.code = code
	a.ResponseWriter.WriteHeader(code)
}

func (a *frontAnswer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func slowly(t *testing.T, to string, delay time.Duration, kind func(*http.Request) string) *slowFront {
	t.Helper()
	target, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	f := &slowFront{sent: map[string]int{}, now: map[string]int{}, peak: map[string]int{}}
	next := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := kind(r)
		f.count(k, 1)
		time.Sleep(delay)
		f.count(k, -1)
		got := &frontAnswer{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(got, r)
		if got.code >= http.StatusBadRequest {
			f.mu.Lock()
			f.failed = append(f.failed, fmt.Sprintf("%s %s: %d", r.Method, r.URL.Path, got.code))
			f.mu.Unlock()
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *slowFront) count(kind string, by int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now[kind] += by
	f.sent[kind] += max(by, 0)
	f.peak[kind] = max(f.peak[kind], f.now[kind])
}

func (f *slowFront) took(kind string) (sent, peak int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sent, peak = f.sent[kind], f.peak[kind]
	f.sent[kind], f.peak[kind] = 0, 0
	return sent, peak
}

// failures lists the calls the server behind the front failed, which a delivery tries again.
func (f *slowFront) failures() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.failed)
}

func method(r *http.Request) string { return r.Method }

func gitHubCall(r *http.Request) string {
	if strings.HasSuffix(r.URL.Path, "/git/blobs") || strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
		return "picture"
	}
	return "other"
}

// A folder's files are checked and sent side by side, up to a bound, a later version sends only what changed, and GitHub
// gets its pictures in one push.
func TestAFolderIsPublishedSeveralFilesAtATime(t *testing.T) {
	t.Parallel()
	cfg := blobstest.StartStrict(t)
	bucket := slowly(t, cfg.Endpoint, 50*time.Millisecond, method)
	cfg.Endpoint = bucket.url
	store, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	fake := githubtest.NewForTest(t)
	github := slowly(t, fake.URL(), 50*time.Millisecond, gitHubCall)
	r := evidenceRigOn(t, evidenceSpec+"review: Check your page.\n", fake, github.url, func(c *config) { c.blobStore, c.keepWindow = store, time.Hour })
	const shots = 23
	var summary strings.Builder
	for i := range shots {
		r.m.host.Put(fmt.Sprintf("/share/report/shots/%d.png", i), fmt.Sprintf("PNG %d", i))
		fmt.Fprintf(&summary, "![shot %d](shots/%d.png)\n\n", i, i)
	}
	r.m.host.Put("/share/report/page.html", "<h1>Run</h1>")
	publish := func(key string) {
		t.Helper()
		r.do(folderReq(r.id, r.taskToken(r.id), map[string]any{
			"path": "/share/report", "entry": "page.html", "line": "pass", "summary": summary.String(), "key": key,
		})).has(t, http.StatusOK)
	}
	several := func(f *slowFront, kind string, want, atMost int) {
		t.Helper()
		if sent, peak := f.took(kind); sent != want || peak < 2 || peak > atMost {
			t.Errorf("%s: %d requests, %d at once; want %d, between 2 and %d at once; failed calls %v", kind, sent, peak, want, atMost, f.failures())
		}
	}

	publish("k1")
	several(bucket, http.MethodPut, shots+1, 8)
	several(bucket, http.MethodHead, 2*(shots+1), 8)

	r.m.host.Put("/share/report/page.html", "<h1>Run again</h1>")
	publish("k2")
	if sent, _ := bucket.took(http.MethodPut); sent != 1 {
		t.Errorf("version 2 sent %d files, want the one that changed", sent)
	}
	several(bucket, http.MethodGet, shots, 8)
	if sent, _ := github.took("picture"); sent != 1 {
		t.Errorf("GitHub got %d writes for %d pictures, want one push; failed calls %v", sent, shots, github.failures())
	}
}
