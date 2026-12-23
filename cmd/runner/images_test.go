package main

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/link/linktest"
	"github.com/IniZio/moor/internal/adapter/transcript"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

var portalImages = wire.Images{Box: "registry.example.org/box:2", Desk: "registry.example.org/desk:2", Relay: "registry.example.org/relay:2", Proxy: "registry.example.org/proxy:2"}

func TestATaskStartsOnTheImagesItsStartNames(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	named := startMsg("t1", 1, 1)
	named.Images = &portalImages
	if err := call(g.ctx, s, wire.KindTaskStart, named, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t2", 1, 1), nil); err != nil {
		t.Fatal(err)
	}
	if want := []wire.Images{portalImages, {}}; !slices.Equal(g.host.images, want) {
		t.Fatalf("the host was asked for %+v, want %+v: the start's images, then none so the runner's own", g.host.images, want)
	}
}

var lockedImages = []string{"registry.example.org/box:1", "registry.example.org/desk:1"}

func offerImages(g *rig, s *link.Session) <-chan wire.ImagesReply {
	out := make(chan wire.ImagesReply, 1)
	go func() {
		var got wire.ImagesReply
		if err := call(g.ctx, s, wire.KindImages, wire.ImagesOffer{Images: portalImages, Keep: lockedImages}, &got); err != nil {
			g.t.Errorf("the images op: %v", err)
		}
		out <- got
	}()
	return out
}

func TestImagesTheLinkNamesArePulledWithoutHoldingAStartBackAndTheReplyGivesTheBoxContent(t *testing.T) {
	g := newRig(t)
	g.host.pullBegun, g.host.pullGate = make(chan struct{}, 1), make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	replied := offerImages(g, s)
	select {
	case <-g.host.pullBegun:
	case <-g.ctx.Done():
		t.Fatal("the runner never began the pull")
	}
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatalf("a start while the pull is under way: %v", err)
	}
	close(g.host.pullGate)
	if got := <-replied; got.Box != "sha256:content-of-"+portalImages.Box {
		t.Fatalf("the reply gave the Box content %q", got.Box)
	}
	if got := g.host.pulled(); len(got) != 1 || got[0] != portalImages {
		t.Fatalf("the host pulled %+v, want %+v once", got, portalImages)
	}
}

func TestOldImagesAreRemovedOnlyOnceTheLinkNamedImagesAreFetched(t *testing.T) {
	g := newRig(t)
	g.host.pullBegun, g.host.pullGate, g.host.tidied = make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 4)
	s, stop := g.startFake()
	defer stop()
	replied := offerImages(g, s)
	<-g.host.pullBegun
	select {
	case <-g.host.tidied:
		t.Fatal("old images were removed while the pull was still under way")
	case <-time.After(100 * time.Millisecond):
	}
	close(g.host.pullGate)
	<-replied
	select {
	case <-g.host.tidied:
	case <-g.ctx.Done():
		t.Fatal("old images were never removed after the pull")
	}
	if got := g.host.tidiedWith(); len(got) != 1 || got[0] != portalImages {
		t.Fatalf("the host was asked to tidy %+v, want %+v once", got, portalImages)
	}
	g.host.mu.Lock()
	defer g.host.mu.Unlock()
	if len(g.host.kept) != 1 || !slices.Equal(g.host.kept[0], lockedImages) {
		t.Fatalf("the tidy kept %q, want the locked %q", g.host.kept, lockedImages)
	}
}

func TestAStartRepliesWithTheCommitItCheckedOutTheBoxImageIdAndTheHarness(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	for _, lazy := range []bool{false, true} {
		msg := startMsg("t1", 1, 1)
		if lazy {
			msg = startMsg("t2", 1, 1)
		}
		msg.LazyBox, msg.Images = lazy, &portalImages
		var got wire.TaskStartReply
		if err := call(g.ctx, s, wire.KindTaskStart, msg, &got); err != nil {
			t.Fatal(err)
		}
		want := wire.TaskStartReply{Commit: fakeHead, BoxImage: "sha256:id-of-" + portalImages.Box, Harness: "standin 1.0"}
		if got != want {
			t.Errorf("a start with lazy box %v replied %+v, want %+v", lazy, got, want)
		}
	}
}

func TestNoImageIsRemovedWhenThePullFailed(t *testing.T) {
	g := newRig(t)
	g.host.pullFails = "pull registry.example.org/box:2: no such image"
	s, stop := g.startFake()
	if err := call(g.ctx, s, wire.KindImages, portalImages, nil); err != nil {
		t.Fatal(err)
	}
	for len(g.host.pulled()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if got := g.host.tidiedWith(); len(got) != 0 {
		t.Fatalf("the host was asked to tidy %+v after a failed pull, want nothing", got)
	}
}

func TestEachRemovedImageIsLoggedWithItsSizeAndAFailedRemovalEndsNothing(t *testing.T) {
	g := newRig(t)
	g.host.tidyOut = []runner.RemovedImage{{Image: "registry.example.org/box:1", Bytes: 3450000000}, {Image: "registry.example.org/desk:1", Bytes: 1200000000}}
	g.host.tidyFails = "remove registry.example.org/relay:1: being used"
	logs := lockedBuffer{wrote: make(chan struct{}, 1)}
	cfg := runnerConfig(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}, "")
	cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := call(g.ctx, s, wire.KindImages, portalImages, nil); err != nil {
		t.Fatal(err)
	}
	if !logs.waitFor(g.ctx, "being used") {
		t.Fatalf("the failed removal was never logged:\n%s", logs.String())
	}
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatalf("a start after a failed removal: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	got := logs.String()
	for _, want := range []string{"image=registry.example.org/box:1 image_bytes=3450000000", "image=registry.example.org/desk:1 image_bytes=1200000000", "being used"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "removed an old task image"); n != 2 {
		t.Errorf("the log has %d lines for removed images, want one each:\n%s", n, got)
	}
}

// lockedBuffer is a log sink the runner and the test both touch. When wrote is set, each write is told on it.
type lockedBuffer struct {
	mu    sync.Mutex
	b     []byte
	wrote chan struct{}
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, p...)
	if l.wrote != nil {
		select {
		case l.wrote <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

// waitFor reports whether s was written before ctx ended. It needs wrote set.
func (l *lockedBuffer) waitFor(ctx context.Context, s string) bool {
	for !strings.Contains(l.String(), s) {
		select {
		case <-l.wrote:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.b)
}

func TestARunnerLinksToAPortalOfTheOlderProtocol(t *testing.T) {
	g := newRig(t)
	g.portal = linktest.Speaking(t, wire.MinProto)
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatalf("a start over a link to an older portal: %v", err)
	}
}

func TestJoinWithoutImageFlagsStartsARunnerThatTakesThePortalsImages(t *testing.T) {
	s := newStandIns()
	url := joinPortal(t, http.StatusOK, &s.joins)
	args := []string{"-portal", url, "-id", "m-1", "-token", "tok", "-key", filepath.Join(t.TempDir(), "k"), "-box-image", "b:1"}
	if err := join(context.Background(), args, s.env()); err != nil {
		t.Fatal(err)
	}
	if len(s.svc.units) != 1 {
		t.Fatalf("%d units installed, want 1", len(s.svc.units))
	}
	argv := s.svc.units[0].argv
	if !slices.Contains(argv, "-box-image") || slices.Contains(argv, "-desk-image") || slices.Contains(argv, "") {
		t.Fatalf("the unit runs %q: it keeps the one image flag given as a fallback and adds no empty one", argv)
	}
}

// Transcript gives the log's reader only for a harness a parser reads, as the desk adapter's does.
func (h *fakeHost) Transcript(_, harness string) runner.TranscriptTail {
	if _, ok := transcript.Follow(harness); !ok {
		return nil
	}
	return h.tail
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

const fakeHead = "5f0e2b19c4d7a1b2c3d4e5f60718293a4b5c6d7e"

func (h *fakeHost) StartedOn(_ context.Context, im wire.Images, harness string) (runner.StartedOn, error) {
	if harness == "" {
		harness = "standin"
	}
	return runner.StartedOn{BoxImage: "sha256:id-of-" + im.Box, Harness: harness + " 1.0"}, nil
}
