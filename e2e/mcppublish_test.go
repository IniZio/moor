package e2e

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// served reads the page of a version as Mia opens it, and the file beside it at sibling through the signed address the
// page names for it, with no sign-in, as the sandboxed page loads it. The page comes back with that address put back
// as sibling, so it reads as published.
func served(t *testing.T, pt *portal, id, version, sibling string) (page, other string) {
	t.Helper()
	read := func(req *http.Request) string {
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s %q", req.URL, resp.Status, b)
		}
		return string(b)
	}
	base := "http://" + pt.addr
	req, err := http.NewRequest(http.MethodGet, base+"/results/"+id+"/"+version, nil)
	must(t, err)
	req.Header.Set(userHeader, "Mia")
	page = read(req)
	ref := regexp.MustCompile(`"(/files/` + id + "/" + version + "/" + regexp.QuoteMeta(sibling) + `\?[^"]*)"`).FindStringSubmatch(page)
	if ref == nil {
		t.Fatalf("the page names no signed address of %s: %s", sibling, page)
	}
	req, err = http.NewRequest(http.MethodGet, base+html.UnescapeString(ref[1]), nil)
	must(t, err)
	return strings.Replace(page, ref[1], sibling, 1), read(req)
}

const firstPage = `<h1>Run</h1><img src="shots/home.png">`

// A stand-in on the newest desk image publishes a folder of two files through the publish tool, the same call again
// answers the same version, another folder makes version 2, and the publish command older images run makes version 3.
func TestThePublishToolServesAFolderOfTwoFilesAndTheOlderCommandStillPublishes(t *testing.T) {
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	l := newLazyTask(t, lazyOpts{env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret", "PORTAL_KEEP_WINDOW=45s",
	}})
	desk := l.name("desk")
	if out, err := runCmd("docker", "exec", desk, "mkdir", "-p", "/share/page/shots", "/share/page2"); err != nil {
		t.Fatalf("mkdir: %v: %s", err, out)
	}
	deskWrite(t, desk, "/share/page/index.html", firstPage)
	deskWrite(t, desk, "/share/page/shots/home.png", "PNG one")
	deskWrite(t, desk, "/share/page2/index.html", "<h1>Run two</h1>")
	deskWrite(t, desk, "/desk/old.html", "<p>An older desk image published this.</p>")
	first := map[string]any{"path": "/share/page", "line": "Two files"}
	got := playTools(t, desk, call("publish", first)+call("publish", first)+call("publish", map[string]any{"path": "/share/page2/", "line": "Second"})+
		"publish /desk/old.html The older command\n"+held, 3)
	id := string(l.id)
	wantText(t, "the first publish", got[0], `^Published version 1 of this task's result, 2 files: http://\S+/results/`+id+`/1\nThe task is \w+\.\n$`)
	wantText(t, "the same publish again", got[1], `^Published version 1 of this task's result, 2 files: `)
	wantText(t, "the second folder", got[2], `^Published version 2 of this task's result, 1 file: http://\S+/results/`+id+`/2\n`)
	standinWait(t, desk, time.Minute, "the older command published", func() bool {
		played := playOut(t, desk)
		return strings.Contains(played, "publish rc=0 published v3,")
	})
	if page, shot := served(t, l.pt, id, "1", "shots/home.png"); page != firstPage || shot != "PNG one" {
		t.Errorf("version 1 serves %q and %q", page, shot)
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 3*time.Minute, "the done task released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}
