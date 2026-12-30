package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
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
	r.publishWith(id, files, func(in *task.PublishInput) { in.Digest, in.Withdraw = digest, withdraw })
}

// publishWith is publish with the input as change leaves it, its digest the entry's path unless change sets one.
func (r filesRig) publishWith(id string, files []file, change func(*task.PublishInput)) {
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
	in := task.PublishInput{Line: "ok", EntryURL: "https://portal.example.test/results/" + id + "/" + task.EntryURLVersion, Digest: files[0].path, Manifest: m}
	change(&in)
	if _, err := svc.Publish(ctx, domain.TaskID(id), in); err != nil {
		r.t.Fatal(err)
	}
}

// page is version n's page as a signed-in person reads it.
func (r filesRig) page(id, n string) reply {
	r.t.Helper()
	return r.do(get("Mia", "/results/"+id+"/"+n))
}

// signed follows a signed-in person's open of the file at p of version n to its signed address, and gives that address.
func (r filesRig) signed(id, n, p string) *url.URL {
	r.t.Helper()
	res := r.do(get("Mia", "/results/"+id+"/"+n+"/files/"+(&url.URL{Path: p}).EscapedPath()))
	if res.code != http.StatusSeeOther || res.header.Get("Cache-Control") != "no-store" {
		r.t.Fatalf("open %s of version %s: %d %v %s", p, n, res.code, res.header, res.body)
	}
	u, err := url.Parse(res.header.Get("Location"))
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

// addresses lists the src, href and poster addresses of an HTML page.
func addresses(page string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?:src|href|poster)="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

// wantAllSigned says every address of page is a signed address of a file of version 1 of id, and gives them.
func wantAllSigned(t *testing.T, page, id string) []*url.URL {
	t.Helper()
	var out []*url.URL
	for _, a := range addresses(page) {
		u, err := url.Parse(a)
		if err != nil || !strings.HasPrefix(u.Path, "/files/"+id+"/1/") || u.Query().Get("sig") == "" || u.Query().Get("exp") == "" {
			t.Errorf("the page names %q, which is no signed address of its files", a)
			continue
		}
		out = append(out, u)
	}
	return out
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

func TestAPageOfFilesIsServedToASignedInPersonAndItsFilesAtSignedAddressesWithNoCookie(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	r.do(get("", "/results/"+id+"/1")).has(t, http.StatusUnauthorized)
	page := r.page(id, "1")
	page.has(t, http.StatusOK, "<h1>Run</h1>")
	prefix := "https://portal.example.test/files/" + id + "/"
	wantCSP := "sandbox allow-scripts allow-popups; default-src 'none'; img-src data: blob: " + prefix + "; media-src data: blob: " + prefix +
		"; font-src data:; style-src 'unsafe-inline' " + prefix + "; script-src 'unsafe-inline' " + prefix + "; base-uri 'none'; form-action 'none'"
	if got := page.header.Get("Content-Security-Policy"); got != wantCSP {
		t.Errorf("Content-Security-Policy\n got %s\nwant %s", got, wantCSP)
	}
	if page.header.Get("Content-Type") != "text/html; charset=utf-8" || page.header.Get("X-Content-Type-Options") != "nosniff" || page.header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers %v", page.header)
	}
	signed := wantAllSigned(t, page.body, id)
	if len(signed) != 2 || signed[0].Path != "/files/"+id+"/1/shots/home page.png" || signed[1].Path != "/files/"+id+"/1/report/run.webm" {
		t.Fatalf("the page names %v", signed)
	}
	img := r.anon(signed[0])
	img.has(t, http.StatusOK)
	if img.body != "\x89PNG fake" || img.header.Get("Content-Type") != "image/png" || img.header.Get("Content-Security-Policy") != wantCSP {
		t.Errorf("the image: %q %v", img.body, img.header)
	}
	r.wantRanges(signed[1])
	exp, sig := newTokens(r.key).signFile(domain.TaskID(id), 1, "absent.png", time.Now().Add(time.Hour))
	r.anon(&url.URL{Path: "/files/" + id + "/1/absent.png", RawQuery: url.Values{"exp": {exp}, "sig": {sig}}.Encode()}).has(t, http.StatusNotFound)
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

func TestAnExpiredTamperedOrOtherFilesSignatureIsRefused(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id, other := runningPlain(t, r.app, ""), runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	r.publish(other, "d1", resultFiles())
	good := r.signed(id, "1", "shots/home page.png")
	q := good.Query()
	tokens := newTokens(r.key)
	query := func(exp, sig string) string { return url.Values{"exp": {exp}, "sig": {sig}}.Encode() }
	for name, raw := range map[string]string{
		"expired":               query(tokens.signFile(domain.TaskID(id), 1, "shots/home page.png", time.Now().Add(-time.Second))),
		"its expiry extended":   query("99999999999", q.Get("sig")),
		"made with another key": query(newTokens([]byte("another key")).signFile(domain.TaskID(id), 1, "shots/home page.png", time.Now().Add(time.Hour))),
		"for another file":      r.signed(id, "1", "report/run.webm").RawQuery,
		"for version 2":         query(tokens.signFile(domain.TaskID(id), 2, "shots/home page.png", time.Now().Add(time.Hour))),
		"for another task":      r.signed(other, "1", "shots/home page.png").RawQuery,
		"with no signature":     "",
		"made-up":               "exp=1&sig=x",
	} {
		if got := r.anon(&url.URL{Path: good.Path, RawQuery: raw}); got.code != http.StatusForbidden {
			t.Errorf("a signature %s: status %d, want 403", name, got.code)
		}
	}
	r.anon(good).has(t, http.StatusOK)
}

func TestAWithdrawnVersionOfFilesIsGoneAndSoAreItsOwnBlobs(t *testing.T) {
	t.Parallel()
	r := newFilesRig(t)
	id := runningPlain(t, r.app, "")
	r.publish(id, "d1", resultFiles())
	old := r.signed(id, "1", "report/index.html")
	second := resultFiles()
	second[0].body = "<h1>Second</h1>"
	r.publish(id, "d2", second, domain.Withdrawal{Version: 1, Reason: "it showed a token"})
	r.do(get("Mia", "/results/"+id+"/1")).has(t, http.StatusGone, "it showed a token")
	r.anon(old).has(t, http.StatusGone)
	r.page(id, "2").has(t, http.StatusOK, "<h1>Second</h1>")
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
	exp, sig := newTokens(a.key).signFile(domain.TaskID(id), 1, "index.html", time.Now().Add(time.Hour))
	if res := a.do(get("", "/files/"+id+"/1/index.html?"+url.Values{"exp": {exp}, "sig": {sig}}.Encode())); res.code != http.StatusNotFound {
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
		n := strconv.Itoa(i + 1)
		open := r.page(id, n)
		loc, _ := url.Parse(open.header.Get("Location"))
		if got := r.anon(loc); open.code != http.StatusSeeOther || got.code != http.StatusOK || got.body != files[i].body {
			t.Errorf("version %s, the entry %s at %s: %d %q", n, files[i].path, open.header.Get("Location"), got.code, got.body)
		}
		for _, f := range files {
			link := r.signed(id, n, f.path)
			if got := r.anon(link); got.code != http.StatusOK || got.body != f.body {
				t.Errorf("version %s, %s at %s: %d %q", n, f.path, link, got.code, got.body)
			}
		}
	}
}

func TestTheFilesPolicyNamesThePortalsOwnAddressWhateverTheHostHeader(t *testing.T) {
	t.Parallel()
	for public, src := range map[string]string{"https://portal.example.test/": "https://portal.example.test", "": ""} {
		r := newFilesRig(t, public)
		id := runningPlain(t, r.app, "")
		r.publish(id, "d1", []file{{"index.html", "text/html", "<p>x"}, {"a.png", "image/png", "png"}})
		pic := r.signed(id, "1", "a.png")
		want := "img-src data: blob:;"
		if src != "" {
			want = "img-src data: blob: " + src + "/files/" + id + "/;"
		}
		q := httptest.NewRequest(http.MethodGet, pic.String(), nil)
		q.Host = "evil.test;script-src"
		got := httptest.NewRecorder()
		r.handler.ServeHTTP(got, q)
		if csp := got.Header().Get("Content-Security-Policy"); got.Code != http.StatusOK || !strings.Contains(csp, want) || strings.Contains(csp, "evil") {
			t.Errorf("public address %q: %d %s", public, got.Code, csp)
		}
	}
}
