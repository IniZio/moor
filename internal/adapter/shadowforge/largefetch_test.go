package shadowforge_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
)

// A clone whose fetch request passes git's http.postBuffer, so git sends it chunked, goes through the copy.
func TestAFetchWhoseRequestPassesGitsPostBufferGoesThroughTheCopy(t *testing.T) {
	up, bare := forgeRepo(t, 0, func(next http.Handler) http.Handler { return next })
	main := mustGit(t, bare, "rev-parse", "refs/heads/main")
	var stream strings.Builder
	for i := range 2000 {
		msg := fmt.Sprintf("b%d\n", i)
		fmt.Fprintf(&stream, "commit refs/heads/b%d\ncommitter a <a@example.test> 1700000000 +0000\ndata %d\n%sfrom %s\n\n", i, len(msg), msg, main)
	}
	fi := exec.Command("git", "fast-import", "--quiet")
	fi.Dir, fi.Stdin = bare, strings.NewReader(stream.String())
	if out, err := fi.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v %s", err, out)
	}
	api := httptest.NewServer(newest(41))
	t.Cleanup(api.Close)
	sh, err := shadowforge.Open(t.Context(), shadowforge.Seed{
		Dir: t.TempDir(), Repo: "acme/shop", Git: strings.TrimSuffix(up, "/acme/shop.git"), API: api.URL,
		Page: "https://moor.example/tasks/7/shadow", Token: func(context.Context) (string, error) { return token, nil }, Store: &memStore{}, PullRequests: domain.AccessWrite,
	})
	if err != nil {
		t.Fatal(err)
	}
	var chunked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TransferEncoding) > 0 && strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			chunked.Add(1)
		}
		sh.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	out, err := git(t, t.TempDir(), "-c", "http.postBuffer=65536", "clone", "-q", "--no-checkout", srv.URL+"/github.com/acme/shop.git", "shop")
	if err != nil {
		t.Errorf("the clone failed: %v: %s", err, out)
	}
	if chunked.Load() == 0 {
		t.Errorf("git sent no chunked fetch request, so the test did not pass the post buffer")
	}
}
