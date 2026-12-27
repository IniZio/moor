// Package blobstest runs an in-process S3-compatible server, so the real adapter is tested over HTTP with no container.
package blobstest

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/adapter/blobs"
)

// Bucket is the bucket Start makes.
const Bucket = "moor"

// Start serves a fresh in-memory bucket until the test ends and returns the config that reaches it. Like a store
// that ignores the checksum a PUT declares, it takes any bytes.
func Start(t testing.TB) blobs.Config { return serve(t, false) }

// StartStrict is Start with the check S3 makes: a PUT whose body does not hash to its x-amz-checksum-sha256 is a 400.
func StartStrict(t testing.TB) blobs.Config { return serve(t, true) }

// StartStamped is Start where each blob is stamped as written at the time now gives, so a test can have a key as old as
// it needs. Only the stamp follows now: the server checks a request's signature against the real clock.
func StartStamped(t testing.TB, now func() time.Time) blobs.Config {
	return serve(t, false, s3mem.WithTimeSource(stamp(now)))
}

type stamp func() time.Time

func (s stamp) Now() time.Time                  { return s().In(time.UTC) }
func (s stamp) Since(t time.Time) time.Duration { return s().Sub(t) }

func serve(t testing.TB, strict bool, opts ...s3mem.Option) blobs.Config {
	t.Helper()
	backend := s3mem.New(opts...)
	if err := backend.CreateBucket(Bucket); err != nil {
		t.Fatal(err)
	}
	h := gofakes3.New(backend).Server()
	if strict {
		h = checksummed(h)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return blobs.Config{Endpoint: srv.URL, Bucket: Bucket, Region: "us-east-1", AccessKey: "test-access", SecretKey: "test-secret"}
}

func checksummed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want := r.Header.Get("X-Amz-Checksum-Sha256"); r.Method == http.MethodPut && want != "" {
			body, err := io.ReadAll(r.Body)
			sum := sha256.Sum256(body)
			if err != nil || base64.StdEncoding.EncodeToString(sum[:]) != want {
				http.Error(w, "<Error><Code>BadDigest</Code></Error>", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		next.ServeHTTP(w, r)
	})
}
