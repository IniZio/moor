package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/cgi"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// heldForge serves the repositories under root and holds the first request, which closes held, until release.
func heldForge(t *testing.T, root string) (host string, held <-chan struct{}, release func()) {
	t.Helper()
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(sh(t, "git", "--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, InheritEnv: []string{"PATH"}}
	arrived, gate := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first.CompareAndSwap(false, true) {
			close(arrived)
			<-gate
		}
		backend.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() {
		release()
		_ = srv.Close()
	})
	return ln.Addr().String(), arrived, release
}

func oneCommitForge(t *testing.T) (host, url, tip string, held <-chan struct{}, release func()) {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "app")
	sh(t, "git", "init", "-q", "-b", "main", work)
	writeFile(t, filepath.Join(work, "data.txt"), "app text\n")
	sh(t, "git", "-C", work, "add", "data.txt")
	sh(t, "git", "-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed", "commit", "-qm", "seed")
	sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(dir, "src", "example-org", "app.git"))
	tip = sh(t, "git", "-C", work, "rev-parse", "--short=12", "HEAD")
	host, held, release = heldForge(t, filepath.Join(dir, "src"))
	return host, "http://" + host + "/example-org/app.git", tip, held, release
}

// leaveRunning ends a checkout's exec once it reached the forge, as a restarted runner's ends, so it runs on in the Box.
func leaveRunning(t *testing.T, box string, c Checkout, held <-chan struct{}) {
	t.Helper()
	earlier := exec.Command("docker", (&Docker{}).checkoutArgs(box, c)...)
	if err := earlier.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held:
	case <-time.After(time.Minute):
		t.Fatal("the earlier checkout never reached the forge")
	}
	_ = earlier.Process.Kill()
	_ = earlier.Wait()
}

func TestACheckoutWaitsForOneAnEarlierRunnerLeftRunningInTheBox(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	host, url, tip, held, release := oneCommitForge(t)

	key := Key{Task: "co1", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: readPortal(t, host), BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	box := d.name(key.Task, string(Box))
	leaveRunning(t, box, Checkout{URL: url, Host: host}, held)

	got := make(chan error, 1)
	var what string
	go func() {
		var err error
		var co CheckedOut
		co, err = d.Checkout(context.Background(), key.Task, domain.MainBox, Checkout{URL: url, Host: host})
		what = co.What
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("the checkout ended while an earlier one still ran in the Box: %q, %v", what, err)
	case <-time.After(2 * time.Second):
	}
	release()
	if err := <-got; err != nil || what != "main at "+tip {
		t.Fatalf("the checkout gave %q, %v, want main at %s", what, err, tip)
	}
	if out := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "cd /workspace && git status --porcelain && cat data.txt"); out != "app text" {
		t.Fatalf("the work tree after both runs: %q", out)
	}
	for want := 1; want <= 2; want++ {
		if n, err := d.Resumed(context.Background(), key.Task); err != nil || n != want {
			t.Fatalf("resumed start %d counted as %d, %v", want, n, err)
		}
	}
}
