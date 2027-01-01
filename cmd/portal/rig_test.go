package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/transcript"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/hostcheck"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/runner/sharetest"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// replica is one portal process on a real listener, so a runner can dial it and a restart can take
// the same address again: the listener stays open across the restart (see heldListener), so no other test's socket can
// take the port in between.
type replica struct {
	*app
	addr string
	srv  *http.Server
	stop func()
	ln   *heldListener
}

func startReplica(t *testing.T, dsn, addr string, opts ...func(*config)) *replica {
	t.Helper()
	return startReplicaOn(t, dsn, holdOn(t, addr), opts...)
}

// restart starts a replica on the same listener r held, for r that has stopped.
func (r *replica) restart(t *testing.T, dsn string, opts ...func(*config)) *replica {
	t.Helper()
	return startReplicaOn(t, dsn, r.ln, opts...)
}

func startReplicaOn(t *testing.T, dsn string, held *heldListener, opts ...func(*config)) *replica {
	t.Helper()
	ln := held.serveOn()
	addr := ln.Addr().String()
	a := newAppOn(t, dsn, append([]func(*config){func(c *config) {
		c.publicURL, c.linkTick = "http://"+addr, 50*time.Millisecond
		c.internalURL, c.internalSecret = "http://"+addr, peerSecret
	}}, opts...)...)
	srv := &http.Server{Handler: a.handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	r := &replica{app: a, addr: addr, srv: srv, ln: held}
	var once sync.Once
	r.stop = func() {
		once.Do(func() {
			_ = srv.Close()
			a.close()
		})
	}
	t.Cleanup(r.stop)
	return r
}

// fakeHost stands in for a Docker host. Ups counts the launches of each task it was asked to make.
type fakeHost struct {
	sharetest.Share
	mu    sync.Mutex
	tasks map[string]runner.Held
	// harness, when set, is the launcher each start ran, and transcript what its desk's transcript files hold.
	harness, transcript string
	ups                 map[string]int
	hosts               [][]wire.EtcHost
	// failCheckout, when set, is why every checkout fails. setups are the setup lines run, where as in a Box a line that
	// worked is not run again for its task, and failSetup, when set, is why each fails.
	failCheckout string
	checkedOut   []string
	setups       []runner.Setup
	failSetup    string
	// setupTail is what a run tells as it goes, and setupGate holds it after that.
	setupTail string
	setupGate chan struct{}
	// warmOutput, when set, makes each warm build ready with that output, and warmFail, when set, fails it with that
	// message instead. With neither, warm builds fail.
	warmOutput, warmFail string
	saves                bool
	// mirrors are the git mirrors the host lists, and mirrorsRemoved the removals asked, in order.
	mirrors        []runner.GitMirror
	mirrorsRemoved [][]domain.Repo
	// execLooked, when set, hears of each look at a running exec. execEnded ends exec 2 with exit code 0.
	execLooked chan struct{}
	execEnded  bool
	// shells are the Box shells opened.
	shells []*echoTTY
}

func (*fakeHost) Resumed(context.Context, wire.Fence) (int, error) { return 1, nil }

func (h *fakeHost) Checkout(_ context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkedOut = append(h.checkedOut, c.Dir)
	if h.failCheckout != "" {
		return runner.CheckedOut{}, errors.New(h.failCheckout)
	}
	return runner.CheckedOut{What: "main at 5f0e2b19c4d7", Head: fakeHead}, nil
}

// fakeCacheHit is what each fill of the fake host gives, a mirror already up to date.
var fakeCacheHit = domain.NewGitCacheHit(domain.GitCacheFacts{Branch: "main", Tip: "5f0e2b19c4d7"})

func (*fakeHost) FillGitCache(context.Context, runner.GitCacheFill) (domain.GitCacheUse, error) {
	return fakeCacheHit, nil
}

// RemoveGitCache removes the fake mirrors of the repositories and records the ask.
func (h *fakeHost) RemoveGitCache(_ context.Context, repos []domain.Repo) (runner.GitCacheRemoval, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mirrorsRemoved = append(h.mirrorsRemoved, repos)
	h.mirrors = slices.DeleteFunc(h.mirrors, func(m runner.GitMirror) bool { return slices.Contains(repos, m.Row.Repo) })
	return runner.GitCacheRemoval{Gone: repos}, nil
}

func (h *fakeHost) Place(context.Context, runner.Place) (string, error) { return "", nil }

func (h *fakeHost) ListGitCache(context.Context) ([]runner.GitMirror, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.mirrors), nil
}

func (h *fakeHost) Setup(_ context.Context, s runner.Setup, tail func(string)) (runner.SetupDone, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failSetup == "" && slices.Contains(h.setups, s) {
		return runner.SetupDone{Output: "installed 41 packages"}, nil
	}
	h.setups = append(h.setups, s)
	if h.setupTail != "" {
		tail(h.setupTail)
	}
	if h.setupGate != nil {
		h.mu.Unlock()
		<-h.setupGate
		h.mu.Lock()
	}
	if h.failSetup != "" {
		return runner.SetupDone{}, errors.New(h.failSetup)
	}
	return runner.SetupDone{Output: "installed 41 packages"}, nil
}

// boxHosts are the hosts each making or waking of a Box was given, in order.
func (h *fakeHost) boxHosts() [][]wire.EtcHost {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.hosts)
}

func (h *fakeHost) askedSetups() []runner.Setup {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Setup(nil), h.setups...)
}

func newFakeHost() *fakeHost {
	return &fakeHost{tasks: map[string]runner.Held{}, ups: map[string]int{}}
}

func (h *fakeHost) Up(_ context.Context, b runner.Box) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !b.NoBox {
		h.hosts = append(h.hosts, b.EtcHosts)
	}
	if b.Proxies.Portal == "" || b.Proxies.BoxToken == "" || b.Proxies.DeskToken == "" {
		return errors.New("fake host: the proxies have no way to the portal")
	}
	cur, ok := h.tasks[b.Fence.Task]
	same := ok && cur.Fence == b.Fence
	if h.upNamed(same, cur, b) {
		return nil
	}
	if same && (b.NoBox || hasBox(cur)) {
		return nil
	}
	if !same {
		h.ups[b.Fence.Task]++
	}
	held := runner.Held{Fence: b.Fence}
	for _, p := range partsOf(b.NoBox) {
		held.Parts = append(held.Parts, runner.Part{Name: p, Container: b.Fence.Task + "-" + p, State: "running"})
	}
	h.tasks[b.Fence.Task] = held
	return nil
}

func hasBox(h runner.Held) bool {
	return slices.ContainsFunc(h.Parts, func(p runner.Part) bool { return p.Name == "box" })
}

// partsOf are the parts an Up brings up: all of them, or with noBox all but the Box, as Docker's Up does.
func partsOf(noBox bool) []string {
	if noBox {
		return []string{"boxproxy", "relay", "deskproxy", "desk"}
	}
	return []string{"boxproxy", "relay", "box", "deskproxy", "desk"}
}

func (h *fakeHost) box(task string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.tasks[task].Parts {
		if p.Name == "box" {
			return p.State
		}
	}
	return ""
}

func (h *fakeHost) Pull(context.Context, wire.Images) error { return nil }

func (h *fakeHost) BoxContent(_ context.Context, im wire.Images) (string, error) {
	return "sha256:" + im.Box, nil
}

func (h *fakeHost) RemoveOldImages(context.Context, wire.Images, []string) ([]runner.RemovedImage, error) {
	return nil, nil
}

func (h *fakeHost) StartedOn(_ context.Context, im wire.Images, harness string) (runner.StartedOn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.harness != "" {
		return runner.StartedOn{BoxImage: "sha256:id-of-" + im.Box, Harness: h.harness + " 2.0"}, nil
	}
	return runner.StartedOn{BoxImage: "sha256:id-of-" + im.Box, Harness: "standin 1.0"}, nil
}

func (h *fakeHost) Usage(_ context.Context, _, harness string) (*domain.Usage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rd, ok := transcript.For(harness)
	if !ok {
		return nil, nil
	}
	u, _ := rd.Read(strings.NewReader(h.transcript))
	return &u, nil
}

func (h *fakeHost) BuildWarm(_ context.Context, b runner.WarmBuild) (runner.WarmBuilt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.warmFail != "":
		return runner.WarmBuilt{}, errors.New(h.warmFail)
	case h.warmOutput == "":
		return runner.WarmBuilt{}, errors.New("fake host: no warm builds")
	}
	return runner.WarmBuilt{State: wire.WarmState{Key: b.Key, Image: "img-" + b.Key[:8], Volume: "vol-" + b.Key[:8], BuiltAt: time.Now().UTC().Truncate(time.Second), Commit: b.Commit, Output: h.warmOutput, ImageBytes: 3 << 29}}, nil
}

func (h *fakeHost) warmsFail(msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.warmFail = msg
}

func (h *fakeHost) Down(_ context.Context, f wire.Fence) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.tasks, f.Task)
	return nil
}

func (h *fakeHost) List(context.Context) ([]runner.Held, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]runner.Held, 0, len(h.tasks))
	for _, t := range h.tasks {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b runner.Held) int { return strings.Compare(a.Fence.Task, b.Fence.Task) })
	return out, nil
}

func (h *fakeHost) holds(task string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.tasks[task]
	return ok
}

func (h *fakeHost) launches(task string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ups[task]
}

// fakeSessions reports every session live until the test ends it. Each viewer gets a terminal that
// echoes its keys, and typed lines make up the screen.
type fakeSessions struct {
	mu      sync.Mutex
	ends    map[string]chan struct{}
	typed   []string
	viewers []*echoTTY
	// onType, when set, is told each typed text before it is recorded.
	onType func(text string)
	// turns tells a task's watch that a typed line started the agent's turn.
	turns map[string]chan struct{}
	// working marks a task whose agent is on a turn: a line typed into it starts no other.
	working map[string]bool
	// blocked refuses every line as an agent that shows a dialog does.
	blocked bool
	// prompts are the tasks' prompts, which the fake takes as a launch takes its own, with no turn of its own.
	prompts map[string]string
	// idles tells a task's watch that the agent's turn of that number ended and it waits for input.
	idles map[string]chan int64
}

func (s *fakeSessions) turn(task string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turns == nil {
		s.turns = map[string]chan struct{}{}
	}
	c := s.turns[task]
	if c == nil {
		c = make(chan struct{}, 1)
		s.turns[task] = c
	}
	return c
}

func (s *fakeSessions) end(task string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ends == nil {
		s.ends = map[string]chan struct{}{}
	}
	c := s.ends[task]
	if c == nil {
		c = make(chan struct{})
		s.ends[task] = c
	}
	return c
}

func (s *fakeSessions) ClearViewers(context.Context, string) error { return nil }

// Watch reports the session live, its agent working once a line is typed, and finished when the test ends it.
func (s *fakeSessions) Watch(ctx context.Context, task string, on func(runner.SessionState)) error {
	on(runner.SessionState{State: "live", Launch: fakeLaunch})
	for {
		select {
		case <-s.turn(task):
			on(runner.SessionState{State: wire.SessionWorking, Launch: fakeLaunch})
			continue
		case n := <-s.idle(task):
			on(runner.SessionState{State: wire.SessionIdle, Turn: n, Launch: fakeLaunch})
			continue
		case <-s.end(task):
			on(runner.SessionState{State: wire.SessionFinished, Code: 1})
		case <-ctx.Done():
		}
		<-ctx.Done()
		return fmt.Errorf("watch: %w", ctx.Err())
	}
}

type runnerLink struct{ *link.Session }

func (runnerLink) Update() *wire.Update { return nil }

func (l runnerLink) Accept(ctx context.Context) (runner.Stream, error) {
	st, err := l.Session.Accept(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept: %w", err)
	}
	return st, nil
}

func dialer(cfg link.AgentConfig) func(ctx context.Context) (runner.Link, error) {
	return func(ctx context.Context) (runner.Link, error) {
		c, _, err := link.Dial(ctx, cfg)
		var refused *link.RefusedError
		switch {
		case errors.As(err, &refused):
			return nil, fmt.Errorf("%w: %w", runner.ErrFatal, err)
		case err != nil:
			return nil, fmt.Errorf("dial: %w", err)
		}
		s, err := link.NewSession(ctx, c, true)
		if err != nil {
			return nil, fmt.Errorf("session: %w", err)
		}
		return runnerLink{s}, nil
	}
}

// machineRig is one enrolled machine: its host, its sessions and the runner that serves them.
type machineRig struct {
	id       string
	key      ed25519.PrivateKey
	host     *fakeHost
	sessions *fakeSessions
	// slots are the runner's slots, 1 when unset.
	slots int
	// promptWait is how long the runner waits for a session's tools before it types the prompt, its default when unset.
	promptWait time.Duration
	// facts, when set, is what the runner reports of its host with each hello.
	facts *hostcheck.Facts
	// cpuStat, when set, is the /proc/stat the runner reads every few milliseconds, in place of the host's.
	cpuStat func() (string, error)
	done    chan error
	stop    context.CancelFunc
}

// enrol adds a machine as Mia on r and joins it with a fresh key under name.
func enrol(t *testing.T, r *replica, name string) *machineRig {
	t.Helper()
	id, token := r.addMachine("Mia")
	body, key := joinBody(t, id, token, name)
	r.do(joinReq(body)).has(t, http.StatusOK)
	return &machineRig{id: id, key: key, host: newFakeHost(), sessions: &fakeSessions{}}
}

// run starts the machine's runner against the replica at addr.
func (m *machineRig) run(t *testing.T, addr string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	agent := link.AgentConfig{URL: "ws://" + addr + "/runner/link", Runner: domain.RunnerID(m.id), Key: m.key, Build: "test"}
	if m.facts != nil {
		agent.Facts = func(context.Context) *hostcheck.Facts { return m.facts }
	}
	cfg := runner.Config{Dial: dialer(agent), Host: m.host, Sessions: m.sessions, Machine: m.id, Slots: max(m.slots, 1), TailEvery: 20 * time.Millisecond, PromptWait: m.promptWait, Memory: func() (uint64, error) { return 64 << 30, nil }}
	if m.cpuStat != nil {
		cfg.CPUStat, cfg.CPUEvery = m.cpuStat, 5*time.Millisecond
	}
	r := runner.New(cfg)
	m.done, m.stop = make(chan error, 1), cancel
	go func() { m.done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-m.done
	})
}

func (a *app) tasks() (*task.Service, *store.Store) {
	a.t.Helper()
	db := a.store()
	return task.New(db, systemClock{}, task.Config{}), db
}

// startTask starts a task as Mia through the portal and returns its id.
func (a *app) startTask(prompt string) domain.TaskID {
	a.t.Helper()
	r := a.do(startJSON("Mia", "example-org/shop-web", prompt))
	r.has(a.t, http.StatusCreated)
	var out struct {
		Task struct{ ID string } `json:"task"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		a.t.Fatal(err)
	}
	return domain.TaskID(out.Task.ID)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func stateIs(t *testing.T, db *store.Store, id domain.TaskID, want domain.State) func() bool {
	return func() bool {
		got, err := db.Load(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return got.State == want
	}
}
