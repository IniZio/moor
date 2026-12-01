package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

var quick = timing{tick: 20 * time.Millisecond, wait: 400 * time.Millisecond, backoff: 10 * time.Millisecond, maxBackoff: 40 * time.Millisecond}

type calls struct {
	mu    sync.Mutex
	auth  []string
	paths []string
}

func (c *calls) add(r *http.Request) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth, c.paths = append(c.auth, r.Header.Get("Authorization")), append(c.paths, r.Method+" "+r.URL.Path)
	return len(c.paths)
}

func (c *calls) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.paths)
}

func portal(t *testing.T, answer func(n int, w http.ResponseWriter, r *http.Request)) (*httptest.Server, *calls) {
	t.Helper()
	c := &calls{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(c.add(r), w, r) }))
	t.Cleanup(srv.Close)
	return srv, c
}

func reply(r wire.BoxAnswer) func(int, http.ResponseWriter, *http.Request) {
	return func(_ int, w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(r) }
}

func envFor(base string) func(string) string {
	vars := map[string]string{"MOOR_PORTAL": base, "MOOR_TASK": "7", "MOOR_TASK_TOKEN": "task.secret"}
	return func(k string) string { return vars[k] }
}

func startBox(t *testing.T, base string) (int, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := run([]string{"start"}, envFor(base), &out, &errw, quick)
	if out.Len() != 0 {
		t.Errorf("box start wrote to stdout, which belongs to the command: %q", out.String())
	}
	return code, errw.String()
}

func TestANewBoxIsAskedForAsTheTaskAndReadyMeansExitZero(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxStarted}))
	code, stderr := startBox(t, srv.URL)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if c.paths[0] != "POST /internal/tasks/7/box" || c.auth[0] != "Bearer task.secret" {
		t.Errorf("the call was %v %v", c.paths, c.auth)
	}
}

func TestARestartedBoxSaysEarlierProcessesAreGone(t *testing.T) {
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxStarted, Restarted: true}))
	if code, stderr := startBox(t, srv.URL); code != 0 || stderr != "Box restarted, earlier processes are gone\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestABoxThatAlreadyRunsIsJustUsed(t *testing.T) {
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning}))
	if code, stderr := startBox(t, srv.URL); code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestAFailedSetupIsTheCommandsErrorWithItsLastLines(t *testing.T) {
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxStarted, SetupFailed: "npm ci\nENOENT package.json"}))
	code, stderr := startBox(t, srv.URL)
	if code != 125 || !strings.Contains(stderr, "setup failed") || !strings.Contains(stderr, "ENOENT package.json") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestARefusedStartSaysWhyAndIsNotRetried(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict, http.StatusInternalServerError, http.StatusBadGateway} {
		srv, c := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "no machine can take the Box", status)
		})
		code, stderr := startBox(t, srv.URL)
		if code != 125 || c.count() != 1 || !strings.Contains(stderr, "no machine can take the Box") {
			t.Errorf("%d: exit %d, %d calls, stderr %q", status, code, c.count(), stderr)
		}
	}
}

func TestAStartThatOutlastsTheWaitSaysRunItAgain(t *testing.T) {
	srv, c := portal(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	code, stderr := startBox(t, srv.URL)
	if code != 124 || c.count() != 1 {
		t.Fatalf("exit %d after %d calls, stderr %q", code, c.count(), stderr)
	}
	if n := strings.Count(stderr, "moor: starting the Box…\n"); n < 3 {
		t.Errorf("%d progress lines in %q", n, stderr)
	}
	if !strings.HasSuffix(stderr, "the Box is still starting, run the command again\n") {
		t.Errorf("stderr %q", stderr)
	}
}

func TestAPortalThatCannotBeReachedIsTriedAgainUntilItAnswers(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	c := &calls{}
	go func() {
		time.Sleep(100 * time.Millisecond)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.add(r)
			_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxStarted})
		}))
		srv.Listener = l
		srv.Start()
		t.Cleanup(srv.Close)
	}()
	code, stderr := startBox(t, "http://"+addr)
	if code != 0 || c.count() != 1 || !strings.Contains(stderr, "could not reach the portal") {
		t.Fatalf("exit %d, %d calls, stderr %q", code, c.count(), stderr)
	}
}

func TestAProxyThatCannotReachThePortalIsTriedAgain(t *testing.T) {
	srv, c := portal(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			http.Error(w, "the proxy could not reach the upstream: dial tcp: connection refused", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxStarted})
	})
	if code, stderr := startBox(t, srv.URL); code != 0 || c.count() != 2 {
		t.Fatalf("exit %d, %d calls, stderr %q", code, c.count(), stderr)
	}
}

func TestAConnectionDroppedWhileWaitingIsTriedAgain(t *testing.T) {
	srv, c := portal(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxRunning})
	})
	if code, stderr := startBox(t, srv.URL); code != 0 || c.count() != 2 {
		t.Fatalf("exit %d, %d calls, stderr %q", code, c.count(), stderr)
	}
}

func TestAPortalThatNeverComesBackGivesUpAtTheWait(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	if code, stderr := startBox(t, "http://"+addr); code != 124 || !strings.Contains(stderr, "run the command again") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestWhatIsMissingIsSaidAndNothingIsSent(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning}))
	for name, tc := range map[string]struct {
		args []string
		env  func(string) string
		want string
	}{
		"no verb":     {nil, envFor(srv.URL), "usage"},
		"a stray arg": {[]string{"start", "now", "later"}, envFor(srv.URL), "usage"},
		"no token":    {[]string{"start"}, func(k string) string { return map[string]string{"MOOR_PORTAL": srv.URL, "MOOR_TASK": "7"}[k] }, "MOOR_TASK_TOKEN"},
	} {
		var out, errw bytes.Buffer
		if code := run(tc.args, tc.env, &out, &errw, quick); code != 2 || !strings.Contains(errw.String(), tc.want) {
			t.Errorf("%s: exit %d, stderr %q", name, code, errw.String())
		}
	}
	if c.count() != 0 {
		t.Errorf("%d calls were sent", c.count())
	}
}

func TestAStartThatFailedSaysWhyWithExit125(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxFailed, Reason: "pull registry.example.org/box:9: not found"}))
	code, stderr := startBox(t, srv.URL)
	if code != 125 || c.count() != 1 || !strings.Contains(stderr, "the Box did not start: pull registry.example.org/box:9: not found") {
		t.Fatalf("exit %d, %d calls, stderr %q", code, c.count(), stderr)
	}
}

func TestAStartThePortalCutShortIsAskedAgain(t *testing.T) {
	srv, c := portal(t, func(n int, w http.ResponseWriter, _ *http.Request) {
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "The Box start did not finish: link closed. Run the command again."})
			return
		}
		_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxStarted})
	})
	code, stderr := startBox(t, srv.URL)
	if code != 0 || c.count() != 2 || !strings.Contains(stderr, "The Box start did not finish: link closed., trying again") {
		t.Fatalf("exit %d, %d calls, stderr %q", code, c.count(), stderr)
	}
}
