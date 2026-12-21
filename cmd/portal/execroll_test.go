package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

// servedReplica is a replica that serves and drains as the portal process does, for a second, and term stops it as
// SIGTERM does.
func servedReplica(t *testing.T, dsn, addr string) (r *replica, term func()) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	addr = ln.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	a := newAppWith(t, ctx, dsn, func(c *config) {
		c.publicURL, c.linkTick = "http://"+addr, 50*time.Millisecond
		c.internalURL, c.internalSecret = "http://"+addr, peerSecret
	})
	served := make(chan error, 1)
	go func() { served <- serve(ctx, ln, a.handler, time.Second) }()
	var once sync.Once
	term = func() {
		once.Do(func() {
			cancel()
			t.Logf("serve: %v", <-served)
			a.close()
		})
	}
	t.Cleanup(term)
	return &replica{app: a, addr: addr, stop: term}, term
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("send: %w", err)
	}
	return resp, nil
}

func callBoxTool(t *testing.T, addr, id, token, tool string, args map[string]any) (string, bool) {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "desk"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: "http://" + addr + "/internal/tasks/" + id + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return "call failed: " + err.Error(), true
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d parts", tool, len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// A portal replica that holds the runner's link stops while another replica's desk waits on an exec through it, as in a
// rollout. The wait goes on where the runner links next, and the desk reads how the exec stands.
func TestAWaitThroughAReplicaThatStopsGoesOnWhereTheRunnerLinksNext(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p, term := servedReplica(t, dsn, "127.0.0.1:0")
	id, m := runningTask(t, p)
	desk := startReplica(t, dsn, "127.0.0.1:0")
	token := p.taskToken(string(id))
	p.do(boxReq(id, token)).has(t, http.StatusOK, `"box":"started"`)
	text, isErr := callBoxTool(t, desk.addr, string(id), token, "box_exec", map[string]any{"name": "main", "command": "sleep 100", "wait_seconds": 0})
	if isErr {
		t.Fatalf("box_exec: %s", text)
	}
	looked := make(chan struct{}, 1)
	m.host.mu.Lock()
	m.host.execLooked = looked
	m.host.mu.Unlock()
	type answer struct {
		text  string
		isErr bool
	}
	waited := make(chan answer, 1)
	go func() {
		text, isErr := callBoxTool(t, desk.addr, string(id), token, "box_exec_wait", map[string]any{"name": "main", "exec": 2, "wait_seconds": 5})
		waited <- answer{text, isErr}
	}()
	<-looked
	go term()
	eventually(t, "the stopping replica closed its listener", func() bool {
		c, err := net.Dial("tcp", p.addr)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
	startReplica(t, dsn, p.addr)
	got := <-waited
	t.Logf("the desk read, error %v: %q", got.isErr, got.text)
	if got.isErr || !strings.HasPrefix(got.text, "still running after ") {
		t.Errorf("error %v, text %q, want how exec 2 stands", got.isErr, got.text)
	}
}

// The replica serving the desk's own wait stops, as in every rollout. The wait answers that the exec runs on before
// the connection ends, and the desk's next wait, through another replica, reads how the exec ended.
func TestAWaitOnAReplicaThatStopsAnswersThatTheExecRunsOn(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0")
	id, m := runningTask(t, p)
	desk, term := servedReplica(t, dsn, "127.0.0.1:0")
	token := p.taskToken(string(id))
	p.do(boxReq(id, token)).has(t, http.StatusOK, `"box":"started"`)
	if text, isErr := callBoxTool(t, desk.addr, string(id), token, "box_exec", map[string]any{"name": "main", "command": "sleep 100", "wait_seconds": 0}); isErr {
		t.Fatalf("box_exec: %s", text)
	}
	looked := make(chan struct{}, 1)
	m.host.mu.Lock()
	m.host.execLooked = looked
	m.host.mu.Unlock()
	waited := make(chan string, 1)
	go func() {
		text, isErr := callBoxTool(t, desk.addr, string(id), token, "box_exec_wait", map[string]any{"name": "main", "exec": 2, "wait_seconds": 300})
		waited <- fmt.Sprintf("error %v: %s", isErr, text)
	}()
	<-looked
	go term()
	select {
	case got := <-waited:
		if !strings.HasPrefix(got, "error false: still running after ") || !strings.Contains(got, ", exec 2, ") {
			t.Fatalf("the desk read %q, want that exec 2 still runs", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer 5s after the desk's replica began to stop")
	}
	m.host.mu.Lock()
	m.host.execEnded = true
	m.host.mu.Unlock()
	if text, isErr := callBoxTool(t, p.addr, string(id), token, "box_exec_wait", map[string]any{"name": "main", "exec": 2}); isErr || !strings.HasPrefix(text, "exit 0 after ") {
		t.Errorf("the next wait: error %v, text %q", isErr, text)
	}
}
