package blobs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
)

func open(t *testing.T, edit func(*blobs.Config)) *blobs.Store {
	t.Helper()
	cfg := blobstest.Start(t)
	if edit != nil {
		edit(&cfg)
	}
	s, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// put uploads the way the runner does: a plain http PUT to a presigned URL.
func put(t *testing.T, s *blobs.Store, key string, data []byte) {
	t.Helper()
	up, err := s.PresignPut(context.Background(), key, int64(len(data)), sha256.Sum256(data), time.Minute)
	if err != nil {
		t.Fatalf("presign %s: %v", key, err)
	}
	if status := upload(t, up, data); status != http.StatusOK {
		t.Fatalf("put %s = %d", key, status)
	}
}

func read(t *testing.T, s *blobs.Store, key string, part domain.BlobRange) string {
	t.Helper()
	r, err := s.Get(context.Background(), key, part)
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	defer func() { _ = r.Close() }()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return string(got)
}

func TestUploadThenGetAndHeadRoundTrip(t *testing.T) {
	s := open(t, nil)
	put(t, s, "results/ab/page.html", []byte("<h1>done</h1>"))
	if got := read(t, s, "results/ab/page.html", domain.BlobRange{}); got != "<h1>done</h1>" {
		t.Errorf("get = %q", got)
	}
	info, err := s.Head(context.Background(), "results/ab/page.html")
	if err != nil || info.Size != 13 {
		t.Errorf("head = %+v, %v", info, err)
	}
}

func TestUploadTakesAnEmptyBlobAndALargeOne(t *testing.T) {
	s := open(t, nil)
	put(t, s, "empty", nil)
	if info, err := s.Head(context.Background(), "empty"); err != nil || info.Size != 0 {
		t.Errorf("empty blob: head = %+v, %v", info, err)
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<18)
	put(t, s, "big", big)
	if got := read(t, s, "big", domain.BlobRange{Offset: 1 << 21, Length: 16}); got != "0123456789abcdef" {
		t.Errorf("range of a 4 MiB blob = %q", got)
	}
}

func TestGetReadsARange(t *testing.T) {
	s := open(t, nil)
	put(t, s, "v.mp4", []byte("0123456789"))
	for name, c := range map[string]struct {
		part domain.BlobRange
		want string
	}{
		"middle":       {domain.BlobRange{Offset: 2, Length: 4}, "2345"},
		"to the end":   {domain.BlobRange{Offset: 7}, "789"},
		"from start":   {domain.BlobRange{Length: 3}, "012"},
		"past the end": {domain.BlobRange{Offset: 8, Length: 100}, "89"},
	} {
		if got := read(t, s, "v.mp4", c.part); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestDeleteThenHeadAndGetSayAbsent(t *testing.T) {
	s := open(t, nil)
	ctx := context.Background()
	put(t, s, "k", []byte("x"))
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Head(ctx, "k"); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Errorf("head after delete = %v", err)
	}
	if _, err := s.Get(ctx, "k", domain.BlobRange{}); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Errorf("get after delete = %v", err)
	}
	if err := s.Delete(ctx, "k"); err != nil {
		t.Errorf("deleting an absent blob = %v", err)
	}
}

func upload(t *testing.T, up domain.BlobUpload, data []byte) int {
	t.Helper()
	return uploadAs(t, up, data, "")
}

func uploadAs(t *testing.T, up domain.BlobUpload, data []byte, contentType string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, up.URL, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range up.Header {
		req.Header.Set(k, v)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func openStrict(t *testing.T) *blobs.Store {
	t.Helper()
	s, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCheckingStoreRefusesPresignedPutOfOtherBytes(t *testing.T) {
	s := openStrict(t)
	data := []byte("declared")
	up, err := s.PresignPut(context.Background(), "p", int64(len(data)), sha256.Sum256(data), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if status := upload(t, up, []byte("DECLARED")); status != http.StatusBadRequest {
		t.Errorf("put of other bytes = %d, want 400", status)
	}
	if _, err := s.Head(context.Background(), "p"); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Errorf("a refused upload left a blob: head = %v", err)
	}
}

func TestPresignedUrlCarriesNoKeyOfTheStore(t *testing.T) {
	cfg := blobstest.Start(t)
	cfg.SecretKey = "very-secret-value"
	s, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	up, err := s.PresignPut(context.Background(), "k", 1, sha256.Sum256([]byte("x")), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(up.URL), []byte(cfg.SecretKey)) {
		t.Errorf("the url holds the secret key: %s", up.URL)
	}
}

func TestPrefixStartsEveryKey(t *testing.T) {
	cfg := blobstest.Start(t)
	plain, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Prefix = "nightly"
	prefixed, err := blobs.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	put(t, prefixed, "a/b", []byte("x"))
	if got := read(t, plain, "nightly/a/b", domain.BlobRange{}); got != "x" {
		t.Errorf("under the prefix = %q", got)
	}
	if _, err := prefixed.Head(context.Background(), "a/b"); err != nil {
		t.Errorf("head through the prefix: %v", err)
	}
}

func TestNewRefusesAnIncompleteConfig(t *testing.T) {
	good := blobstest.Start(t)
	for name, edit := range map[string]func(*blobs.Config){
		"endpoint":   func(c *blobs.Config) { c.Endpoint = "" },
		"bucket":     func(c *blobs.Config) { c.Bucket = "" },
		"access key": func(c *blobs.Config) { c.AccessKey = "" },
		"secret key": func(c *blobs.Config) { c.SecretKey = "" },
		"bad url":    func(c *blobs.Config) { c.Endpoint = "not a url" },
	} {
		c := good
		edit(&c)
		if _, err := blobs.New(c); err == nil {
			t.Errorf("a config without a valid %s was accepted", name)
		}
	}
}

func TestHeadReportsWhatAConfirmationNeeds(t *testing.T) {
	s := openStrict(t)
	data := []byte("<h1>done</h1>")
	up, err := s.PresignPut(context.Background(), "page", int64(len(data)), sha256.Sum256(data), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if status := uploadAs(t, up, data, "text/html"); status != http.StatusOK {
		t.Fatalf("put = %d", status)
	}
	info, err := s.Head(context.Background(), "page")
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != int64(len(data)) || info.ContentType != "text/html" {
		t.Errorf("head = %+v", info)
	}
	if want := sha256.Sum256(data); info.Sum == nil || *info.Sum != want {
		t.Errorf("head sum = %v, want %x", info.Sum, want)
	}
}

// A presigned GET reads the blob under its key, as a runner fetches a saved session, through an address that signs that
// key and the time it lasts. The fake bucket checks no signature, so a changed key is S3's refusal, not this test's.
func TestAPresignedGetReadsItsOwnBlobAndNoOther(t *testing.T) {
	s := open(t, nil)
	put(t, s, "sessions/t1/aa", []byte("turn 1\n"))
	put(t, s, "sessions/t2/bb", []byte("another task's turn\n"))
	get, err := s.PresignGet(context.Background(), "sessions/t1/aa", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	fetch := func(url string) (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
		for k, v := range get.Header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := fetch(get.URL); code != http.StatusOK || body != "turn 1\n" {
		t.Fatalf("the GET gave %d %q, want the blob", code, body)
	}
	u, err := url.Parse(get.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasSuffix(u.Path, "/sessions/t1/aa") || q.Get("X-Amz-Expires") != "60" || q.Get("X-Amz-Signature") == "" || !strings.Contains(q.Get("X-Amz-SignedHeaders"), "host") {
		t.Fatalf("the address %s does not sign the key and a minute's life", get.URL)
	}
}
