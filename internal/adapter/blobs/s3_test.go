package blobs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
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

func put(t *testing.T, s *blobs.Store, key string, data []byte) {
	t.Helper()
	if err := s.Put(context.Background(), key, bytes.NewReader(data), int64(len(data)), sha256.Sum256(data)); err != nil {
		t.Fatalf("put %s: %v", key, err)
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

func TestPutThenGetAndHeadRoundTrip(t *testing.T) {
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

func TestPutTakesAnEmptyBlobAndALargeOne(t *testing.T) {
	s := open(t, nil)
	put(t, s, "empty", nil)
	if info, err := s.Head(context.Background(), "empty"); err != nil || info.Size != 0 {
		t.Errorf("empty blob: head = %+v, %v", info, err)
	}
	if err := s.Put(context.Background(), "empty-wrong", bytes.NewReader(nil), 0, sha256.Sum256([]byte("x"))); !errors.Is(err, domain.ErrBlobMismatch) {
		t.Errorf("empty bytes with another sum = %v, want ErrBlobMismatch", err)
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

// stores are the two kinds of store a Put meets: one that checks the declared sha256, which refuses wrong bytes, and
// one that does not, where the adapter has to see them by hashing what it sent.
var stores = map[string]func(testing.TB) blobs.Config{"checking": blobstest.StartStrict, "unchecking": blobstest.Start}

func openAs(t *testing.T, start func(testing.TB) blobs.Config) *blobs.Store {
	t.Helper()
	s, err := blobs.New(start(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPutRefusesBytesThatMissTheDeclaredSum(t *testing.T) {
	for name, start := range stores {
		t.Run(name, func(t *testing.T) { putRefusesWrongSum(t, openAs(t, start)) })
	}
}

func putRefusesWrongSum(t *testing.T, s *blobs.Store) {
	data := []byte("the bytes")
	wrong := sha256.Sum256([]byte("other bytes"))
	err := s.Put(context.Background(), "k", bytes.NewReader(data), int64(len(data)), wrong)
	if !errors.Is(err, domain.ErrBlobMismatch) {
		t.Fatalf("put with the wrong sum = %v, want ErrBlobMismatch", err)
	}
	if _, err := s.Head(context.Background(), "k"); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Errorf("a refused put left a blob: head = %v", err)
	}
}

func TestPutRefusesBytesThatMissTheDeclaredSize(t *testing.T) {
	for name, start := range stores {
		t.Run(name, func(t *testing.T) { putRefusesWrongSize(t, openAs(t, start)) })
	}
}

func putRefusesWrongSize(t *testing.T, s *blobs.Store) {
	data := []byte("the bytes")
	for name, size := range map[string]int64{"short": int64(len(data)) + 4, "long": int64(len(data)) - 4} {
		err := s.Put(context.Background(), name, bytes.NewReader(data), size, sha256.Sum256(data))
		if !errors.Is(err, domain.ErrBlobMismatch) {
			t.Errorf("%s: put = %v, want ErrBlobMismatch", name, err)
		}
		if _, err := s.Head(context.Background(), name); !errors.Is(err, domain.ErrBlobAbsent) {
			t.Errorf("%s: a refused put left a blob: head = %v", name, err)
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

func TestPresignedPutLetsAnotherClientUpload(t *testing.T) {
	s := open(t, nil)
	data := []byte("uploaded by the runner")
	up, err := s.PresignPut(context.Background(), "up/1", int64(len(data)), sha256.Sum256(data), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if status := upload(t, up, data); status != http.StatusOK {
		t.Fatalf("put to the presigned url = %d", status)
	}
	if got := read(t, s, "up/1", domain.BlobRange{}); got != string(data) {
		t.Errorf("get after the presigned put = %q", got)
	}
}

func upload(t *testing.T, up domain.BlobUpload, data []byte) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, up.URL, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range up.Header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestCheckingStoreRefusesPresignedPutOfOtherBytes(t *testing.T) {
	s := openAs(t, blobstest.StartStrict)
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
