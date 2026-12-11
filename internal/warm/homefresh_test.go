package warm_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/warm/warmtest"
)

var errGitHub = errors.New("github timed out")

// staleRig is a replica that holds home h1 while the newest is h2. It counts the asks for the newest, which tipErr fails.
type staleRig struct {
	*rig
	tipErr error
	asked  int
	log    bytes.Buffer
}

func newStaleRig(t *testing.T) *staleRig {
	t.Helper()
	r, ms := repoRig(t, shop)
	s := &staleRig{rig: r}
	r.home.at["h2"] = warm.HomeRepo{Commit: "h2", Setup: "make setup", Patches: []domain.Patch{{Name: "a.patch", Diff: "new"}}}
	r.mem = warmtest.NewMemory()
	r.svc = warm.New(warm.Config{
		Store: r.mem, Forge: r.forge, Home: r.home, Allowed: allowed{shop}, Machines: ms, Clock: r.clock, BoxImage: "box@sha256:1",
		Log: slog.New(slog.NewTextHandler(&s.log, nil)),
		NewestHome: func(context.Context) (domain.Commit, error) {
			s.asked++
			return "h2", s.tipErr
		},
	})
	r.mem.Ran(shop, "m1", r.clock.Now())
	return s
}

func (s *staleRig) wantHome(want domain.Commit) {
	s.t.Helper()
	rows := s.rows(shop, "m1")
	if len(rows) != 1 || rows[0].HomeCommit != want {
		s.t.Fatalf("rows = %+v, want one at home %s", rows, want)
	}
}

func TestAPrepareAskedForOrQueuedReadsTheNewestHome(t *testing.T) {
	for name, prepare := range map[string]func(*staleRig) error{
		"Prepare now": func(s *staleRig) error { _, err := s.buildNow(shop); return err },
		"a sweep":     func(s *staleRig) error { return s.svc.Sweep(context.Background()) },
		"a task":      func(s *staleRig) error { s.pick(); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStaleRig(t)
			if err := prepare(s); err != nil {
				t.Fatal(err)
			}
			s.wantHome("h2")
			b, ok, err := s.svc.Next(context.Background(), "m1")
			if err != nil || !ok || len(b.Patches) != 1 || b.Patches[0].Diff != "new" {
				t.Errorf("the machine builds %+v, %v, %v, want the newest patch", b, ok, err)
			}
		})
	}
}

func TestAPrepareWhoseNewestHomeCannotBeReadUsesTheCopyHeldAndTheLogSaysWhy(t *testing.T) {
	for name, fail := range map[string]func(*staleRig){
		"its commit": func(s *staleRig) { s.tipErr = errGitHub },
		"its files":  func(s *staleRig) { s.home.unreachable = "h2" },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStaleRig(t)
			fail(s)
			if _, err := s.buildNow(shop); err != nil {
				t.Fatal(err)
			}
			s.wantHome("h1")
			if got := s.log.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, errGitHub.Error()) || !strings.Contains(got, "home=h1") {
				t.Errorf("the log does not say the prepare uses home h1 and why: %s", got)
			}
		})
	}
}

func TestReadingTheRepositoriesAsksForNoNewestHome(t *testing.T) {
	s := newStaleRig(t)
	info, err := s.svc.Repository(context.Background(), shop)
	if err != nil || info.HomeCommit != "h1" || s.asked != 0 {
		t.Errorf("home %s, asked %d times, %v, want the held h1 and no ask", info.HomeCommit, s.asked, err)
	}
}
