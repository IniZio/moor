package main

import (
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/wire"
)

func TestARunnerWithNoImageFlagsRunsATaskOnTheImagesThePortalNamed(t *testing.T) {
	h, prefix := realHostWith(t, docker.Images{})
	g := rigWithin(t, 3*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	named := h.start
	named.Images = &wire.Images{Box: testImages.Box, Desk: testImages.Desk, Relay: testImages.Relay, Proxy: testImages.Proxy}
	if err := call(g.ctx, s, wire.KindTaskStart, named, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live in the desk", sessionIs("t1", "live"))
	for part, want := range map[string]string{"box": testImages.Box, "desk": testImages.Desk, "relay": testImages.Relay, "boxproxy": testImages.Proxy} {
		if got := dockerLines(t, "inspect", "-f", "{{.Config.Image}}", prefix+"-t1-"+part); len(got) != 1 || got[0] != want {
			t.Errorf("%s runs %v, want %s", part, got, want)
		}
	}
}

func TestAnImageThatCannotBePulledFailsTheStartWithTheReason(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 3*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	missing := prefix + "-missing.invalid/box:none"
	named := h.start
	named.Images = &wire.Images{Box: missing}
	err := call(g.ctx, s, wire.KindTaskStart, named, nil)
	if err == nil || !strings.Contains(err.Error(), "pull "+missing) {
		t.Fatalf("the start answered %v, want a failure that names the pull of %s", err, missing)
	}
	if left := running(t, prefix); len(left) != 0 {
		t.Fatalf("a start that could not pull left %v running", left)
	}
}

func TestATaskWithNoImageAnywhereFailsBeforeTouchingTheHost(t *testing.T) {
	h, prefix := realHostWith(t, docker.Images{})
	g := rigWithin(t, time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	err := call(g.ctx, s, wire.KindTaskStart, h.start, nil)
	if err == nil || !strings.Contains(err.Error(), "no box image") {
		t.Fatalf("the start answered %v, want one that says no box image is named", err)
	}
	nothingLeft(t, prefix)
}
