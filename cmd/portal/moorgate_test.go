package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/cli"
)

// basicGate stands in for a sign-in proxy that takes a user and password on every request, names the person to the
// portal in the user header and refuses anyone else, as oauth2-proxy does with its password file.
func basicGate(t *testing.T, portalAddr, user, password string) string {
	t.Helper()
	to, _ := url.Parse("http://" + portalAddr)
	proxy := httputil.NewSingleHostReverseProxy(to)
	proxy.FlushInterval = -1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != password {
			http.Error(w, "the gate's sign-in page", http.StatusForbidden)
			return
		}
		r.Header.Del("Authorization")
		r.Header.Set(userHeader, u)
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func moorAs(ctx context.Context, dir, portal, stdin string, out io.Writer, args ...string) int {
	env := cli.Env{ConfigDir: dir, In: strings.NewReader(stdin), Out: out, Err: out, Getenv: func(k string) string {
		if k == "MOOR_PORTAL" {
			return portal
		}
		return ""
	}}
	return cli.Run(ctx, args, env)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.b.Write(p)
	if err != nil {
		return n, fmt.Errorf("buffer: %w", err)
	}
	return n, nil
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// followEvents runs moor events on the task and gives a stop that checks it printed an event row and ended cleanly on
// the interrupt.
func followEvents(t *testing.T, dir, portal, id string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var events syncBuffer
	done := make(chan int, 1)
	go func() { done <- moorAs(ctx, dir, portal, "", &events, "events", id) }()
	return func() {
		t.Helper()
		eventually(t, "an event row printed", func() bool { return strings.Contains(events.String(), `"seq":`) })
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("moor events ended with %d on an interrupt: %s", code, events.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("moor events kept running after its context ended")
		}
	}
}

func TestMoorBehindAPasswordGateReadsAndSteersATask(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	taskID, _ := runningTask(t, p)
	id := string(taskID)
	gate := basicGate(t, p.addr, "Ana", "open sesame")
	dir := t.TempDir()
	steps := []struct {
		stdin string
		args  []string
		ok    bool
		has   string
	}{
		{"wrong\n", []string{"login", "-user", "Ana"}, false, "refused Ana"},
		{"open sesame\n", []string{"login", "-user", "Ana"}, true, "Signed in as Ana"},
		{"", []string{"task", id}, true, "Fix the checkout"},
		{"", []string{"screen", id}, true, "from the line"},
		{"", []string{"screen", "999999"}, false, "no task #999999"},
	}
	var stopEvents func()
	for i, s := range steps {
		var out syncBuffer
		code := moorAs(context.Background(), dir, gate, s.stdin, &out, s.args...)
		if (code == 0) != s.ok || !strings.Contains(out.String(), s.has) {
			t.Fatalf("moor %s exited %d: %s", strings.Join(s.args, " "), code, out.String())
		}
		if i == 1 {
			stopEvents = followEvents(t, dir, gate, id)
			typeThroughGate(t, gate, id, "from the line")
		}
	}
	stopEvents()
	if code := moorAs(context.Background(), dir, gate, "", io.Discard, "logout"); code != 0 {
		t.Fatalf("moor logout exited %d", code)
	}
	var out syncBuffer
	if code := moorAs(context.Background(), dir, gate, "", &out, "task", id); code == 0 || !strings.Contains(out.String(), "moor login") {
		t.Errorf("moor task after logout exited %d: %s", code, out.String())
	}
}

// typeThroughGate types a line into the task's session through the gate as Ana, as its page's message box does.
func typeThroughGate(t *testing.T, gate, id, text string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, gate+"/api/tasks/"+id+"/input", strings.NewReader(`{"text":"`+text+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("Ana", "open sesame")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("type through the gate: status %d", resp.StatusCode)
	}
}
