package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// filesRig is a portal with a blob store, and the files it uploads the way the publish tool will.
type filesRig struct {
	*app
	blobs *blobs.Store
}

func newFilesRig(t *testing.T, public ...string) filesRig {
	t.Helper()
	store, err := blobs.New(blobstest.Start(t))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t, func(c *config) { c.blobStore, c.publicURL = store, append(public, "https://portal.example.test")[0] })
	a.withRepos()
	return filesRig{app: a, blobs: store}
}

// file is one file of a result: its path, content type and bytes.
type file struct{ path, kind, body string }

// publish uploads files through presigned PUTs and publishes them as the next version of id through the task service.
func (r filesRig) publish(id, digest string, files []file, withdraw ...domain.Withdrawal) {
	r.t.Helper()
	ctx := context.Background()
	m := &domain.ResultManifest{Entry: files[0].path}
	for _, f := range files {
		sum := domain.BlobSum(sha256.Sum256([]byte(f.body)))
		up, err := r.blobs.PresignPut(ctx, domain.ResultBlobKey(domain.TaskID(id), sum), int64(len(f.body)), sum, time.Minute)
		if err != nil {
			r.t.Fatal(err)
		}
		put, _ := http.NewRequestWithContext(ctx, http.MethodPut, up.URL, strings.NewReader(f.body))
		for k, v := range up.Header {
			put.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(put)
		if err != nil || res.StatusCode != http.StatusOK {
			r.t.Fatalf("upload %s: %v %v", f.path, res, err)
		}
		_ = res.Body.Close()
		m.Files = append(m.Files, domain.ResultFile{Path: f.path, Size: int64(len(f.body)), Sum: sum, ContentType: f.kind})
	}
	_, db := r.tasks()
	svc := task.New(db, systemClock{}, task.Config{Blobs: r.blobs})
	in := task.PublishInput{Line: "ok", EntryURL: "https://portal.example.test/results/" + id + "/" + task.EntryURLVersion, Digest: digest, Manifest: m, Withdraw: withdraw}
	if _, err := svc.Publish(ctx, domain.TaskID(id), in); err != nil {
		r.t.Fatal(err)
	}
}

// entry follows a signed-in person's open of version n to the address that serves its files, and gives that address.
func (r filesRig) entry(id, n string) *url.URL {
	r.t.Helper()
	res := r.do(get("Mia", "/results/"+id+"/"+n))
	if res.code != http.StatusSeeOther || res.header.Get("Cache-Control") != "no-store" {
		r.t.Fatalf("open version %s: %d %v %s", n, res.code, res.header, res.body)
	}
	u, err := url.Parse(res.header.Get("Location"))
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// anon reads u with no person and no cookie, with the extra headers given as name, value pairs.
func (r filesRig) anon(u *url.URL, headers ...string) reply {
	r.t.Helper()
	q := get("", u.String())
	q.headers = map[string]string{}
	for i := 0; i+1 < len(headers); i += 2 {
		q.headers[headers[i]] = headers[i+1]
	}
	got := r.do(q)
	if got.header.Get("Set-Cookie") != "" {
		r.t.Errorf("%s set a cookie", u)
	}
	return got
}

var video = strings.Repeat("0123456789", 50)

func resultFiles() []file {
	return []file{
		{"report/index.html", "text/html; charset=utf-8", `<h1>Run</h1><img src="../shots/home page.png"><video src="run.webm" controls></video>`},
		{"shots/home page.png", "image/png", "\x89PNG fake"},
		{"report/run.webm", "video/webm", video},
	}
}

func TestAPageOfFilesServesItsSiblingsToItsAddressAloneWithNoCookie(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	entry := r.entry(id, "1")
	prefix := strings.TrimSuffix(entry.Path, "report/index.html")
	if !strings.HasPrefix(prefix, "/results/"+id+"/1/") || strings.Count(prefix, "/") != 5 {
		t.Fatalf("the page is served at %s", entry)
	}
	page := r.anon(entry)
	page.has(t, http.StatusOK, "<h1>Run</h1>")
	wantCSP := "sandbox allow-scripts allow-popups; default-src 'none'; img-src data: blob: https://portal.example.test" + prefix + "; media-src data: blob: https://portal.example.test" + prefix +
		"; font-src data:; style-src 'unsafe-inline' https://portal.example.test" + prefix + "; script-src 'unsafe-inline' https://portal.example.test" + prefix + "; base-uri 'none'; form-action 'none'"
	if got := page.header.Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("Content-Security-Policy\n got %s\nwant %s", got, wantCSP)
	}
	if page.header.Get("Content-Type") != "text/html; charset=utf-8" || page.header.Get("X-Content-Type-Options") != "nosniff" || page.header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers %v", page.header)
	}
	img := r.anon(entry.ResolveReference(&url.URL{Path: "../shots/home page.png"}))
	img.has(t, http.StatusOK)
	if img.body != "\x89PNG fake" || img.header.Get("Content-Type") != "image/png" || img.header.Get("Content-Security-Policy") != wantCSP {
		t.Errorf("the image: %q %v", img.body, img.header)
	}
	r.wantRanges(entry.ResolveReference(&url.URL{Path: "run.webm"}))
	r.anon(entry.ResolveReference(&url.URL{Path: "absent.png"})).has(t, http.StatusNotFound)
}

// wantRanges reads parts of the video at u the way a browser seeking in it does.
func (r filesRig) wantRanges(u *url.URL) {
	r.t.Helper()
	for rng, want := range map[string]string{"bytes=13-26": video[13:27], "bytes=490-": video[490:], "bytes=-5": video[495:], "bytes=495-9999": video[495:]} {
		part := r.anon(u, "Range", rng)
		if part.code != http.StatusPartialContent || part.body != want || part.header.Get("Content-Type") != "video/webm" || !strings.HasSuffix(part.header.Get("Content-Range"), "/500") {
			r.t.Errorf("%s: %d %q %v", rng, part.code, part.body, part.header)
		}
	}
	for _, rng := range []string{"", "bytes=0-1,4-5", "bytes=9-3", "items=0-1"} {
		if whole := r.anon(u, "Range", rng); whole.code != http.StatusOK || whole.body != video || whole.header.Get("Accept-Ranges") != "bytes" {
			r.t.Errorf("%q: %d %v", rng, whole.code, whole.header)
		}
	}
	for _, rng := range []string{"bytes=500-", "bytes=-0"} {
		r.anon(u, "Range", rng).has(r.t, http.StatusRequestedRangeNotSatisfiable)
	}
}

func TestAnExpiredOrTamperedAddressIsRefused(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id, other := runningPlain(t, r.app, ""), runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	r.publish(other, "d1", resultFiles())
	good := r.entry(id, "1").Path
	grant := strings.Split(good, "/")[4]
	tokens := newTokens(r.key)
	for name, g := range map[string]string{
		"expired":             tokens.grant(domain.TaskID(id), 1, time.Now().Add(-time.Second)),
		"its expiry extended": strings.Replace(grant, strings.Split(grant, ".")[0], "99999999999", 1),
		"its MAC changed":     grant[:len(grant)-2] + "AA",
		"for version 2":       tokens.grant(domain.TaskID(id), 2, time.Now().Add(time.Hour)),
		"for another task":    strings.Split(r.entry(other, "1").Path, "/")[4],
		"made-up":             "x",
	} {
		if got := r.anon(&url.URL{Path: strings.Replace(good, grant, g, 1)}); got.code != http.StatusForbidden {
			t.Errorf("a grant %s: status %d, want 403", name, got.code)
		}
	}
	r.anon(&url.URL{Path: good}).has(t, http.StatusOK)
}

func TestAWithdrawnVersionOfFilesIsGoneAndSoAreItsOwnBlobs(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	old := r.entry(id, "1")
	second := resultFiles()
	second[0].body = "<h1>Second</h1>"
	r.publish(id, "d2", second, domain.Withdrawal{Version: 1, Reason: "it showed a token"})
	r.do(get("Mia", "/results/"+id+"/1")).has(t, http.StatusGone, "it showed a token")
	r.anon(old).has(t, http.StatusGone)
	r.anon(r.entry(id, "2")).has(t, http.StatusOK, "<h1>Second</h1>")
	ctx := context.Background()
	if _, err := r.blobs.Head(ctx, domain.ResultBlobKey(domain.TaskID(id), sha256.Sum256([]byte(resultFiles()[0].body)))); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Errorf("the withdrawn page's blob: %v", err)
	}
	if _, err := r.blobs.Head(ctx, domain.ResultBlobKey(domain.TaskID(id), sha256.Sum256([]byte(video)))); err != nil {
		t.Errorf("the video version 2 shares was deleted: %v", err)
	}
}

func TestAPortalWithNoBlobStoreRefusesFilesAndServesInlinePages(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	a.do(publishReq(id, a.taskToken(id), "k1", "ok", "<h1>Inline</h1>")).has(t, http.StatusOK)
	_, db := a.tasks()
	m := &domain.ResultManifest{Entry: "index.html", Files: []domain.ResultFile{{Path: "index.html", Size: 1, ContentType: "text/html"}}}
	in := task.PublishInput{Line: "ok", EntryURL: "https://portal.example.test/results/" + id + "/{version}", Digest: "d2", Manifest: m}
	if _, err := task.New(db, systemClock{}, task.Config{}).Publish(context.Background(), domain.TaskID(id), in); !errors.Is(err, domain.ErrNoBlobStore) {
		t.Fatalf("a manifest publish with no store: %v", err)
	}
	got := a.do(get("Mia", "/results/"+id+"/1"))
	got.has(t, http.StatusOK)
	if got.body != "<h1>Inline</h1>" || !bytes.Contains([]byte(got.header.Get("Content-Security-Policy")), []byte("img-src data: blob:;")) {
		t.Errorf("the inline page: %q %v", got.body, got.header)
	}
	if res := a.do(get("", "/results/"+id+"/1/"+newTokens(a.key).grant(domain.TaskID(id), 1, time.Now().Add(time.Hour))+"/index.html")); res.code != http.StatusNotFound {
		t.Errorf("an inline page under a files address: %d", res.code)
	}
}

func TestAFileNamedWithPercentSpacesOrLettersBeyondASCIIIsServedOnce(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	files := []file{{"100%.png", "image/png", "hundred"}, {"home page.png", "image/png", "home"}, {"café ü.png", "image/png", "cafe"}, {"%41.png", "image/png", "percent41"}, {"A.png", "image/png", "plain A"}}
	for i := range files {
		r.publish(id, "d"+files[i].path, append(append([]file{files[i]}, files[:i]...), files[i+1:]...))
		entry := r.entry(id, strconv.Itoa(i+1))
		if got := r.anon(entry); got.code != http.StatusOK || got.body != files[i].body {
			t.Errorf("version %d, the entry %s at %s: %d %q", i+1, files[i].path, entry, got.code, got.body)
		}
		for _, f := range files {
			link := entry.ResolveReference(&url.URL{Path: f.path})
			if got := r.anon(link); got.code != http.StatusOK || got.body != f.body {
				t.Errorf("version %d, %s at %s: %d %q", i+1, f.path, link, got.code, got.body)
			}
		}
	}
}

func TestTheFilesPolicyNamesThePortalsOwnAddressWhateverTheHostHeader(t *testing.T) {
	t.Parallel()
	for public, src := range map[string]string{"https://portal.example.test/": "https://portal.example.test", "": ""} {
		r := newFilesRig(t, public)
		id := runningPlain(t, r.app, "")
		r.publish(id, "d1", []file{{"index.html", "text/html", "<p>x"}})
		entry := r.entry(id, "1")
		want := "img-src data: blob:;"
		if src != "" {
			want = "img-src data: blob: " + src + strings.TrimSuffix(entry.Path, "index.html") + ";"
		}
		q := httptest.NewRequest(http.MethodGet, entry.String(), nil)
		q.Host = "evil.test;script-src"
		got := httptest.NewRecorder()
		r.handler.ServeHTTP(got, q)
		if csp := got.Header().Get("Content-Security-Policy"); got.Code != http.StatusOK || !strings.Contains(csp, want) || strings.Contains(csp, "evil") {
			t.Errorf("public address %q: %d %s", public, got.Code, csp)
		}
	}
}
