package web

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// makingKeeper holds Box web of mia's, still being made until the reads-th read of the Boxes, and as after stands from then.
type makingKeeper struct {
	*heldKeeper
	reads atomic.Int64
	ready int64
	after domain.Box
}

func (k *makingKeeper) AllBoxes(context.Context) ([]domain.Box, error) {
	b := k.after
	if k.reads.Add(1) < k.ready {
		b.State, b.Reason = domain.HeldBoxCreating, ""
	}
	return []domain.Box{b}, nil
}

func TestBoxNewAndBoxStartAnswerOnceTheBoxRunsOrFailedWithWhy(t *testing.T) {
	web := domain.Box{ID: 2, Key: domain.HeldBoxKey(2), Owner: "github.com/mia", Name: "web", Host: "m1", State: domain.HeldBoxRunning}
	withRepo, failed := web, web
	withRepo.Repo = shopWeb
	failed.State, failed.Reason = domain.HeldBoxFailed, "make setup\nE: no package left-pad"
	const why = "Box web failed and keeps its name until you box_delete it. Why:\nmake setup\nE: no package left-pad\n"
	for _, c := range []struct {
		tool  string
		after domain.Box
		ready int64
		want  string
		isErr bool
	}{
		{"box_new", web, 5, "Box web runs on m1. box_exec takes the name web.\n", false},
		{"box_new", withRepo, 5, "Box web runs on m1 with example-org/shop-web set up. box_exec takes the name web.\n", false},
		{"box_new", failed, 5, why, true},
		{"box_start", web, 5, "Box web runs on m1. box_exec takes the name web.\n", false},
		{"box_start", failed, 5, why, true},
		{"box_start", failed, 0, why, true},
	} {
		k := &makingKeeper{heldKeeper: &heldKeeper{}, ready: c.ready, after: c.after}
		srv := newPersonRig().toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = k, boxesOf{} })
		text, isErr := asPerson(t, srv, "mia.session", c.tool, map[string]any{"name": "web", "wait_seconds": 60})
		if text != c.want || isErr != c.isErr {
			t.Errorf("%s of a Box that comes to %s: error %v, %q, want %v, %q", c.tool, c.after.State, isErr, text, c.isErr, c.want)
		}
		if slices.ContainsFunc(k.asked, func(a string) bool { return a == "start github.com/mia web" }) {
			t.Errorf("%s asked to start a Box that was not asleep: %q", c.tool, k.asked)
		}
	}
}

func TestABoxWaitThatEndsFirstSaysHowToGoOnAndRefusesAWaitOutOfBounds(t *testing.T) {
	k := &makingKeeper{heldKeeper: &heldKeeper{}, ready: 1 << 40, after: domain.Box{ID: 2, Key: domain.HeldBoxKey(2), Owner: "github.com/mia", Name: "web"}}
	stopping := make(chan struct{})
	srv := newPersonRig().toolPortal(t, func(c *Config, d *Deps) { d.HeldBoxes, d.BoxList, c.Stopping = k, boxesOf{}, stopping })
	const still = "Box web is still being made after 0s. Call box_start with the name web to wait for it.\n"
	for _, tool := range []string{"box_new", "box_start"} {
		if text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"name": "web", "wait_seconds": 0}); isErr || text != still {
			t.Errorf("%s with no wait: error %v, %q", tool, isErr, text)
		}
		if text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"name": "web", "wait_seconds": 301}); !isErr || text != "wait_seconds is 0 to 300, not 301\n" {
			t.Errorf("%s with 301: error %v, %q", tool, isErr, text)
		}
	}
	if len(k.asked) != 1 {
		t.Errorf("a refused wait made or started a Box: %q", k.asked)
	}
	time.AfterFunc(50*time.Millisecond, func() { close(stopping) })
	if text, isErr := asPerson(t, srv, "mia.session", "box_start", map[string]any{"name": "web"}); isErr || text != still {
		t.Errorf("a replica that stops: error %v, %q", isErr, text)
	}
}
