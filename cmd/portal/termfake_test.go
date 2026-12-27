package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

const peerSecret = "replicas-share-this"

func (s *fakeSessions) Attach(_ context.Context, a wire.TermAttach) (runner.TTY, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &echoTTY{mode: a.Mode, out: make(chan []byte, 16), closed: make(chan struct{})}
	s.viewers = append(s.viewers, t)
	return t, nil
}

func (s *fakeSessions) Screen(context.Context, string, int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.typed, "\n"), nil
}

// onTyped calls fn with each typed text before it is recorded.
func (s *fakeSessions) onTyped(fn func(text string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onType = fn
}

// Type records a line and starts the agent's turn on it.
func (s *fakeSessions) Type(_ context.Context, task, text string) error {
	s.mu.Lock()
	fn, blocked := s.onType, s.blocked
	s.mu.Unlock()
	if blocked {
		return fmt.Errorf("type into %s: %w", task, runner.ErrBlocked)
	}
	if fn != nil {
		fn(text)
	}
	s.mu.Lock()
	if s.prompts[task] == text {
		s.mu.Unlock()
		return nil
	}
	s.typed = append(s.typed, text)
	s.mu.Unlock()
	s.mu.Lock()
	started := s.working[task]
	if s.working == nil {
		s.working = map[string]bool{}
	}
	s.working[task] = true
	s.mu.Unlock()
	if started {
		return nil
	}
	select {
	case s.turn(task) <- struct{}{}:
	default:
	}
	return nil
}

// keysOf is every key that reached a viewer's terminal in mode.
func (s *fakeSessions) keysOf(mode string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all strings.Builder
	for _, v := range s.viewers {
		if v.mode == mode {
			all.WriteString(v.keys())
		}
	}
	return all.String()
}

type echoTTY struct {
	mode   string
	box    domain.BoxName
	out    chan []byte
	closed chan struct{}
	once   sync.Once
	mu     sync.Mutex
	got    strings.Builder
}

func (t *echoTTY) Read(p []byte) (int, error) {
	select {
	case b := <-t.out:
		return copy(p, b), nil
	case <-t.closed:
		return 0, io.EOF
	}
}

func (t *echoTTY) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.got.Write(p)
	t.mu.Unlock()
	t.out <- append([]byte("echo:"), p...)
	return len(p), nil
}

func (t *echoTTY) keys() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.got.String()
}

func (t *echoTTY) Resize(wire.Size) error { return nil }

func (t *echoTTY) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

// fakeLaunch is the launch every fake session runs, as the desk's wrapper labels it and names it in the MCP URL.
const fakeLaunch = "L1"

// Start lists the portal's MCP tools as a harness does once it is up, so the runner types the task's prompt.
func (s *fakeSessions) Start(_ context.Context, t wire.TaskStart, _ string) error {
	s.mu.Lock()
	if s.prompts == nil {
		s.prompts = map[string]string{}
	}
	s.prompts[t.Task] = t.Prompt
	if s.deskEnvs == nil {
		s.deskEnvs = map[string][]wire.EnvVar{}
	}
	s.deskEnvs[t.Task] = t.DeskEnv
	s.mu.Unlock()
	go listTools(t)
	return nil
}

func listTools(t wire.TaskStart) {
	body := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	req, err := http.NewRequest(http.MethodPost, strings.TrimSuffix(t.Proxies.Portal, "/")+"/internal/tasks/"+t.Task+"/mcp?launch="+fakeLaunch, body)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+t.Proxies.TaskToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func (s *fakeSessions) Put(context.Context, string, string, string) error { return nil }
