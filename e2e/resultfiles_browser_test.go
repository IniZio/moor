//go:build browser

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	goimage "image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A result published as files, opened in a real headless Chrome through agent-browser: the page runs sandboxed with
// an opaque origin and no cookie, and still shows its sibling image and plays and seeks its sibling media from their
// signed addresses.
func TestAResultOfFilesShowsItsImageAndSeeksItsMediaInABrowser(t *testing.T) {
	dir := t.TempDir()
	bucket := fakeBucket(t)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.endpoint, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret",
	}}
	pt.start(t)
	page := `<h1>Run</h1><img id="shot" src="shots/home.png"><video id="clip" src="clip.wav" preload="auto" controls></video>`
	id := publishFiles(t, pt.dsn, bucket, map[string]resultFile{
		"index.html": {"text/html; charset=utf-8", []byte(page)}, "shots/home.png": {"image/png", pngOf(t, 40, 30)}, "clip.wav": {"audio/wav", tone(2)},
	})
	session := "files-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/results/"+string(id)+"/1")
	if u := ab("get", "url"); !strings.HasSuffix(u, "/results/"+string(id)+"/1") {
		t.Fatalf("the result opened at %s", u)
	}
	if src := ab("eval", `document.getElementById("shot").getAttribute("src")`); !strings.Contains(src, "/files/"+string(id)+"/1/shots/home.png?exp=") {
		t.Errorf("the picture is at %s, not its signed address", src)
	}
	if got := ab("eval", `[self.origin, (() => { try { return document.cookie } catch { return "no cookie jar" } })()].join("|")`); got != `"null|no cookie jar"` {
		t.Errorf("the page's origin and cookies: %s", got)
	}
	eventually(t, 20*time.Second, "the image shown and the media loaded", func() bool {
		return ab("eval", `document.getElementById("shot").naturalWidth + "|" + Math.round(document.getElementById("clip").duration)`) == `"40|2"`
	})
	ab("eval", `document.getElementById("clip").currentTime = 1.5`)
	eventually(t, 20*time.Second, "the media seeked", func() bool {
		return ab("eval", `!document.getElementById("clip").seeking && document.getElementById("clip").currentTime >= 1.4`) == "true"
	})
}

type resultFile struct {
	kind string
	body []byte
}

// bucket is an in-memory S3 bucket named moor, which takes unsigned requests. The portal reads it through its own
// adapter; the test writes it and says what it holds over plain HTTP.
type bucket struct {
	domain.NoBlobs
	endpoint string
}

func fakeBucket(t *testing.T) bucket {
	t.Helper()
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	return bucket{endpoint: srv.URL}
}

func (b bucket) Head(ctx context.Context, key string) (domain.BlobInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, b.endpoint+"/moor/"+key, nil)
	if err != nil {
		return domain.BlobInfo{}, fmt.Errorf("head %s: %w", key, err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return domain.BlobInfo{}, fmt.Errorf("head %s: %w", key, err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return domain.BlobInfo{}, errors.Join(domain.ErrBlobAbsent, errors.New(res.Status))
	}
	return domain.BlobInfo{Size: res.ContentLength}, nil
}

func (b bucket) put(t *testing.T, key string, body []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, b.endpoint+"/moor/"+key, bytes.NewReader(body))
	must(t, err)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("put %s: %s", key, res.Status)
	}
}

// publishFiles puts files in the bucket and publishes them as version 1 of a new running task, index.html its page.
func publishFiles(t *testing.T, dsn string, b bucket, files map[string]resultFile) domain.TaskID {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, dsn)
	must(t, err)
	t.Cleanup(db.Close)
	svc := task.New(db, clock{}, task.Config{Blobs: b})
	id, err := db.NextTaskID(ctx)
	must(t, err)
	_, err = svc.StartByPerson(ctx, task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Show the run", By: "Mia"})
	must(t, err)
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		_, err := svc.Report(ctx, id, r)
		must(t, err)
	}
	m := &domain.ResultManifest{Entry: "index.html"}
	for path, f := range files {
		sum := domain.BlobSum(sha256.Sum256(f.body))
		b.put(t, domain.ResultBlobKey(id, sum), f.body)
		m.Files = append(m.Files, domain.ResultFile{Path: path, Size: int64(len(f.body)), Sum: sum, ContentType: f.kind})
	}
	_, err = svc.Publish(ctx, id, task.PublishInput{Line: "ok", EntryURL: "http://portal/results/" + string(id) + "/{version}", Digest: "d1", Manifest: m})
	must(t, err)
	return id
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := goimage.NewRGBA(goimage.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, h/2, color.RGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	must(t, png.Encode(&b, img))
	return b.Bytes()
}

// tone is seconds of a 440 Hz tone as an 8 kHz, 8-bit mono WAV file.
func tone(seconds int) []byte {
	const rate = 8000
	data := make([]byte, rate*seconds)
	for i := range data {
		data[i] = byte(128 + 100*math.Sin(2*math.Pi*440*float64(i)/rate))
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate), uint16(1), uint16(8)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}
