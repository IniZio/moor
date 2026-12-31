package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/herdr/herdrtest"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/link/linktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/runner/sharetest"
	"github.com/IniZio/moor/internal/wire"
)

var (
	partNames     = []string{"boxproxy", "relay", "box", "deskproxy", "desk"}
	deskPartNames = []string{"boxproxy", "relay", "deskproxy", "desk"}
	heldPartNames = []string{"boxproxy", "relay", "box"}
	inPartNames   = []string{"deskproxy", "desk"}
)

// fakeHost stands in for the Docker host: it outlives every runner a test starts, as the host does.
type fakeHost struct {
	sharetest.Share
	mu    sync.Mutex
	tasks map[string]runner.Held
	// shells are the Box shells opened, each with the Box's name as its command.
	shells     ttys
	screens    fakeScreens
	failScreen string
	transcript string
	tail       runner.TranscriptTail
	ups        int
	images     []wire.Images
	warms      []*wire.WarmState
	builds     []runner.WarmBuild
	built      wire.WarmState
	failBuild  string
	// builtGitCache is how each warm build's checkout used the mirror.
	builtGitCache domain.GitCacheUse
	// checkouts are the checkouts asked for, in order. failCheckout, when set, is why each one fails.
	checkouts    []runner.Checkout
	failCheckout string
	// trees are the work trees a checkout made, by task and directory: a later checkout of one keeps it.
	trees map[string]bool
	// refuseCheckout, when set, refuses each guarded checkout with it, as a held Box with a person's own clone does.
	refuseCheckout string
	// setups are the setup lines asked for, in order. failSetup, when set, is why each fails, and setupOut is what a
	// run that works printed. As in a Box, a line that worked is not run again: setupRuns counts the runs. A run tells
	// setupTails as it goes, then waits on setupGate, and tells its start on setupBegun.
	setups     []runner.Setup
	failSetup  string
	setupOut   string
	putBack    string
	setupRuns  int
	setupDone  map[string]bool
	setupTails []string
	setupGate  chan struct{}
	setupBegun chan struct{}
	// upNotes are the steps Up tells as it goes, and checkoutGate, when set, holds each checkout until it is closed or
	// its context ends. checkoutBegun, when set, is told each checkout as it begins.
	upNotes       [][2]string
	checkoutGate  chan struct{}
	checkoutBegun chan struct{}
	// resumes counts per task the starts carried on after a runner restart, kept by the host as a Box keeps it.
	resumes map[string]int
	// pulls are the images asked to be pulled in the background, in order. A pull begun is told on pullBegun, and when
	// pullGate is set it is held until the gate is closed or the pull's context ends.
	pulls     []wire.Images
	pullBegun chan struct{}
	pullGate  chan struct{}
	// pullFails, when set, is why each pull fails. tidies are the images named to each removal of old images, in order,
	// told on tidied. tidyOut is what a removal removed and tidyFails, when set, is why it failed.
	pullFails  string
	tidies     []wire.Images
	kept       [][]string
	tidied     chan struct{}
	tidyOut    []runner.RemovedImage
	tidyFails  string
	removes    [][]string
	removed    wire.WarmRemoveReply
	failRemove string
	// flips counts the Box stops and starts that changed its state. sleeps are the Boxes asked to sleep, in order.
	flips  int
	sleeps []domain.BoxName
	// boxUps counts the Boxes Up made. readers are the checkouts asked for before a Box, in order, and failReader, when
	// set, is why each fails.
	boxUps int
	upped  []runner.Box
	// hostsAtStart are the hosts each start of a stopped Box was given.
	hostsAtStart [][]wire.EtcHost
	readers      []runner.Checkout
	failReader   string
	// readerGate, when set, holds each reader checkout until it is closed or its context ends, and onReader is told
	// each as it begins. places are the placements asked for, and events the reader ends and downs, in order.
	readerGate chan struct{}
	onReader   func(runner.Checkout)
	places     []runner.Place
	events     []string
	// The fields from fills on drive the fake mirror: see FillGitCache, readerCheckout and RemoveGitCache.
	fills          []runner.GitCacheFill
	fillUse        domain.GitCacheUse
	failFill       string
	filled         bool
	fillBegun      chan struct{}
	fillGate       chan struct{}
	mirrorCheckout domain.MirrorCheckout
	mirrorsGone    [][]domain.Repo
	mirrors        []runner.GitMirror
	mirrorsBusy    []domain.Repo
	// downGate, when set, holds each Down until it is closed, once it has told downBegun.
	downGate, downBegun chan struct{}
	// deskStarted, when set, is told the task whose stopped desk a revive started.
	deskStarted func(task string)

	execs map[domain.BoxName][]*fakeExec
	// execLooks and boxLooks count the looks at one exec and at all of a Box's.
	execLooks, boxLooks int
	warmSaves
	lookedFor [][]int
}

func (h *fakeHost) RemoveOldImages(_ context.Context, im wire.Images, keep []string) ([]runner.RemovedImage, error) {
	h.mu.Lock()
	h.tidies, h.kept = append(h.tidies, im), append(h.kept, keep)
	h.mu.Unlock()
	if h.tidied != nil {
		h.tidied <- struct{}{}
	}
	if h.tidyFails != "" {
		return h.tidyOut, errors.New(h.tidyFails)
	}
	return h.tidyOut, nil
}

func (h *fakeHost) tidiedWith() []wire.Images {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]wire.Images(nil), h.tidies...)
}

func (h *fakeHost) Pull(ctx context.Context, im wire.Images) error {
	h.mu.Lock()
	h.pulls = append(h.pulls, im)
	h.mu.Unlock()
	if h.pullBegun != nil {
		h.pullBegun <- struct{}{}
	}
	if h.pullGate != nil {
		select {
		case <-h.pullGate:
		case <-ctx.Done():
		}
	}
	if h.pullFails != "" {
		return errors.New(h.pullFails)
	}
	return nil
}

func (h *fakeHost) BoxContent(_ context.Context, im wire.Images) (string, error) {
	return "sha256:content-of-" + im.Box, nil
}

func (h *fakeHost) BuildWarm(_ context.Context, b runner.WarmBuild) (runner.WarmBuilt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.builds = append(h.builds, b)
	if h.failBuild != "" {
		return runner.WarmBuilt{GitCache: h.builtGitCache}, errors.New(h.failBuild)
	}
	return runner.WarmBuilt{State: h.built, GitCache: h.builtGitCache}, nil
}

func (h *fakeHost) askedBuilds() []runner.WarmBuild {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.WarmBuild(nil), h.builds...)
}

func (h *fakeHost) warmed() []*wire.WarmState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*wire.WarmState(nil), h.warms...)
}

func (h *fakeHost) pulled() []wire.Images {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]wire.Images(nil), h.pulls...)
}

// fakeCommit is what the fake host says it checked out.
const fakeCommit = "5f0e2b19c4d7"

func (h *fakeHost) Checkout(ctx context.Context, c runner.Checkout) (runner.CheckedOut, error) {
	if c.Reader != nil {
		return h.gatedReader(ctx, c)
	}
	if h.checkoutBegun != nil {
		h.checkoutBegun <- struct{}{}
	}
	if h.checkoutGate != nil {
		select {
		case <-h.checkoutGate:
		case <-ctx.Done():
			return runner.CheckedOut{}, fmt.Errorf("fake host: %w", ctx.Err())
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkouts = append(h.checkouts, c)
	if h.refuseCheckout != "" && c.Guard {
		return runner.CheckedOut{}, &domain.StartRefusedError{Reason: h.refuseCheckout}
	}
	if h.failCheckout != "" {
		return runner.CheckedOut{}, errors.New(h.failCheckout)
	}
	tree := c.Task + "/" + c.Dir
	kept := h.trees[tree]
	if h.trees == nil {
		h.trees = map[string]bool{}
	}
	h.trees[tree] = true
	if c.Ref != "" {
		return runner.CheckedOut{What: strings.TrimPrefix(c.Ref, "refs/") + " at " + c.Commit, Kept: kept}, nil
	}
	return runner.CheckedOut{What: "main at " + fakeCommit, Head: fakeHead, Kept: kept}, nil
}

func (h *fakeHost) readerCheckout(c runner.Checkout) (runner.CheckedOut, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.readers = append(h.readers, c)
	if h.failReader != "" {
		return runner.CheckedOut{}, errors.New(h.failReader)
	}
	var mc domain.MirrorCheckout
	if c.Reader.Mirror != (domain.Repo{}) {
		mc = fakeMirrorCheckout()
		if h.mirrorCheckout != (domain.MirrorCheckout{}) {
			mc = h.mirrorCheckout
		}
	}
	return runner.CheckedOut{What: "main at " + fakeCommit, Head: fakeHead, Mirror: mc}, nil
}

func (h *fakeHost) askedReaders() []runner.Checkout {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Checkout(nil), h.readers...)
}

func (h *fakeHost) madeBoxes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.boxUps
}

func (h *fakeHost) Resumed(_ context.Context, f wire.Fence) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.resumes == nil {
		h.resumes = map[string]int{}
	}
	h.resumes[f.Task]++
	return h.resumes[f.Task], nil
}

func (h *fakeHost) Setup(ctx context.Context, s runner.Setup, tail func(string)) (runner.SetupDone, error) {
	h.mu.Lock()
	h.setups = append(h.setups, s)
	again := h.setupDone[s.Task]
	h.mu.Unlock()
	if !again {
		if err := h.runSetup(ctx, tail); err != nil {
			return runner.SetupDone{}, err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failSetup != "" {
		return runner.SetupDone{}, errors.New(h.failSetup)
	}
	if !again {
		h.setupRuns++
		if h.setupDone == nil {
			h.setupDone = map[string]bool{}
		}
		h.setupDone[s.Task] = true
	}
	return runner.SetupDone{PutBack: h.putBack, Output: h.setupOut}, nil
}

func (h *fakeHost) runSetup(ctx context.Context, tail func(string)) error {
	if h.setupBegun != nil {
		h.setupBegun <- struct{}{}
	}
	for _, o := range h.setupTails {
		tail(o)
	}
	if h.setupGate != nil {
		select {
		case <-h.setupGate:
		case <-ctx.Done():
			return fmt.Errorf("fake host: %w", ctx.Err())
		}
	}
	return nil
}

func (h *fakeHost) ranSetups() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.setupRuns
}

func (h *fakeHost) askedSetups() []runner.Setup {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Setup(nil), h.setups...)
}

func (h *fakeHost) asked() []runner.Checkout {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]runner.Checkout(nil), h.checkouts...)
}

func (h *fakeHost) Up(_ context.Context, b runner.Box) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.images = append(h.images, b.Images)
	h.warms = append(h.warms, b.Warm)
	for _, n := range h.upNotes {
		b.Note(n[0], n[1])
	}
	cur, ok := h.tasks[b.Fence.Task]
	if ok && wire.Newer(cur.Fence, b.Fence) {
		return errors.New("fake host: stale key")
	}
	h.upped = append(h.upped, b)
	if b.Revive {
		return h.revive(cur, b)
	}
	want := partNames
	switch {
	case b.In != "":
		want = inPartNames
	case b.NoBox:
		want = deskPartNames
	case b.Held:
		want = heldPartNames
	case b.Name != "" && b.Name != domain.MainBox:
		want = []string{b.Name.Part()}
	}
	if !ok || cur.Fence != b.Fence {
		h.ups++
		cur = runner.Held{Fence: b.Fence}
	}
	h.tasks[b.Fence.Task] = h.withParts(cur, want)
	return nil
}

// withParts is held with a running container for each part of want it has none for.
func (h *fakeHost) withParts(held runner.Held, want []string) runner.Held {
	held.Parts = slices.Clone(held.Parts)
	for _, p := range want {
		if i := slices.IndexFunc(held.Parts, func(x runner.Part) bool { return x.Name == p }); i >= 0 {
			held.Parts[i].State = "running"
			continue
		}
		held.Parts = append(held.Parts, runner.Part{Name: p, Container: "c-" + held.Fence.Task + "-" + p, State: "running"})
		if _, isBox := domain.BoxOfPart(p); isBox {
			h.boxUps++
		}
	}
	return held
}

func (h *fakeHost) Down(_ context.Context, f wire.Fence) error {
	if h.downGate != nil {
		h.downBegun <- struct{}{}
		<-h.downGate
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, "down")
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

// clears records the tasks whose stale viewers the runner cleared.
type clears struct{ calls chan string }

func (c *clears) clear(_ context.Context, task string) error {
	c.calls <- task
	return nil
}

type rig struct {
	t      *testing.T
	ctx    context.Context
	portal *linktest.Portal
	host   *fakeHost
	desks  *desks
	ttys   *ttys
	// cleared is each task the runner cleared viewers of, in order.
	cleared *clears
	// slots, when set, is how many slots the runner has, in place of its one.
	slots int
	// clear is how a runner ends the viewers in a desk: recorded by default, a real host's own in Docker tests.
	clear func(ctx context.Context, task string) error
	// heldDir is the runner's directory for held lines, kept across the runners one rig starts.
	heldDir string
	// promptWait, when set, is how long a started session's prompt waits for the moor tools.
	promptWait time.Duration
	// cloneWait, when set, bounds each forge clone, and session is the link a clone is asked on.
	cloneWait time.Duration
	session   *link.Session
	// restoreWait, when set, bounds how long a saved session's files are fetched.
	restoreWait time.Duration
	// log, when set, is the runner's logger in place of the one that writes to the test's stderr.
	log *slog.Logger
}

func newRig(t *testing.T) *rig { return rigWithin(t, 20*time.Second) }

func rigWithin(t *testing.T, limit time.Duration) *rig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	t.Cleanup(cancel)
	g := &rig{t: t, ctx: ctx, portal: linktest.New(t), host: &fakeHost{tasks: map[string]runner.Held{}}, desks: &desks{cores: map[string]*herdrtest.Core{}}, ttys: &ttys{}, cleared: &clears{calls: make(chan string, 64)}}
	g.clear = g.cleared.clear
	g.heldDir = t.TempDir()
	return g
}

// start runs a runner and returns the portal's end of its link and a stop that ends the runner
// as a process exit would, and checks it returned cleanly.
func (g *rig) start(h runner.Host, connect func(context.Context, string) (io.ReadWriteCloser, error)) (*link.Session, func()) {
	g.t.Helper()
	cfg := runnerConfig(g.portal.Agent(), h, sessions{connect: connect, attach: g.ttys.attach, clear: g.clear, argv: []string{"harness"}}, "")
	cfg.TurnSettle = 20 * time.Millisecond
	if g.slots > 0 {
		cfg.Slots = g.slots
	}
	cfg.HeldDir = g.heldDir
	cfg.PromptWait = g.promptWait
	cfg.CloneWait = g.cloneWait
	cfg.RestoreWait = g.restoreWait
	if g.log != nil {
		cfg.Log = g.log
	}
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		g.t.Fatal(err)
	}
	return s, func() {
		cancel()
		if err := <-done; err != nil {
			g.t.Errorf("runner ended with %v", err)
		}
	}
}

func (g *rig) startFake() (*link.Session, func()) { return g.start(g.host, g.desks.connect) }

func call(ctx context.Context, s *link.Session, op wire.Kind, body, out any) error {
	st, err := s.Open(ctx, op, body, out)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if err := st.Close(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return nil
}

func startMsg(task string, run, gen int64) wire.TaskStart {
	return wire.TaskStart{Fence: wire.Fence{Task: task, Run: run, Gen: gen}, Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "fix the build", Proxies: wire.ProxyAccess{Portal: "http://portal.invalid", BoxToken: "box.t", DeskToken: "desk.t"}, Harness: "standin"}
}
