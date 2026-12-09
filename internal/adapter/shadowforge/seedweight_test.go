package shadowforge_test

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
)

// sent counts the requests a forge took and the bytes it answered with.
type sent struct{ n, requests atomic.Int64 }

type countingWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (c countingWriter) Write(b []byte) (int, error) {
	c.n.Add(int64(len(b)))
	return c.ResponseWriter.Write(b) //nolint:wrapcheck // the test's own writer
}

func (s *sent) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, password, _ := r.BasicAuth(); password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "no credential", http.StatusUnauthorized)
			return
		}
		s.requests.Add(1)
		next.ServeHTTP(countingWriter{w, &s.n}, r)
	})
}

func httpServer(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func randomBytes(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return string(b)
}

func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", name)
	mustGit(t, dir, "commit", "-q", "-m", name)
}

// weight is how many 100 KB files the heavy forge's history holds, 2 MB in all.
const weight = 20

// A Try's seed copies the forge's history without its files, and a blobless fill from the shadow, as a Box's
// mirror fill asks for, gets none either: each costs a small part of the 2 MB the forge's files take, as a run's
// fill from the forge does. The files the Box then checks out still come, from the forge through the shadow, in one
// fetch, not one fetch a file.
func TestASeedAndABloblessFillCostAsLittleAsARunsFill(t *testing.T) {
	var forgeSent, shadowSent sent
	up := forgeBehind(t, weight, forgeSent.gate)
	const most = weight * 100 << 10 / 10
	g, err := shadowforge.SeedGit(t.Context(), t.TempDir(), up, token)
	if err != nil {
		t.Fatal(err)
	}
	if n := forgeSent.n.Swap(0); n > most {
		t.Errorf("the seed took %d bytes from the forge, want at most %d", n, most)
	}
	srv := httpServer(t, shadowSent.gate(g))
	fill := t.TempDir()
	mustGit(t, fill, "init", "-q", "--bare")
	mustGit(t, fill, "fetch", "-q", "--filter=blob:none", srv+"/acme/shop.git", "+refs/heads/*:refs/heads/*", "HEAD")
	if n := shadowSent.n.Load(); n > most {
		t.Errorf("a blobless fill took %d bytes from the shadow, want at most %d", n, most)
	}
	dir := filepath.Join(t.TempDir(), "box")
	forgeSent.requests.Store(0)
	mustGit(t, ".", "clone", "-q", "--filter=blob:none", srv+"/acme/shop.git", dir)
	if n := forgeSent.requests.Load(); n > 4 {
		t.Errorf("the checkout of %d files made %d requests of the forge, want one fetch", weight, n)
	}
	if st, err := os.Stat(filepath.Join(dir, "heavy-3.bin")); err != nil || st.Size() != 100<<10 {
		t.Errorf("the checkout's heavy-3.bin: %v, want 100 KB", err)
	}
}
