package main

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/adapter/link/linktest"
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

func TestImagesTheLinkNamesAreFetchedInTheBackgroundAndNeverHoldAStartBack(t *testing.T) {
	g := newRig(t)
	g.host.pullBegun, g.host.pullGate = make(chan struct{}, 1), make(chan struct{})
	s, stop := g.startFake()
	defer stop()
	if err := call(g.ctx, s, wire.KindImages, portalImages, nil); err != nil {
		t.Fatalf("the images op did not return while the pull is held: %v", err)
	}
	select {
	case <-g.host.pullBegun:
	case <-g.ctx.Done():
		t.Fatal("the runner never began the pull")
	}
	if err := call(g.ctx, s, wire.KindTaskStart, startMsg("t1", 1, 1), nil); err != nil {
		t.Fatalf("a start while the pull is under way: %v", err)
	}
	close(g.host.pullGate)
	if got := g.host.pulled(); len(got) != 1 || got[0] != portalImages {
		t.Fatalf("the host pulled %+v, want %+v once", got, portalImages)
	}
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
