package machine

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// noteStore records each update note a machine row gets.
type noteStore struct {
	Store
	mu     sync.Mutex
	notes  []domain.MachineUpdate
	box    [2]string
	layout domain.MachineLayout
	slots  int
}

// TasksOn is a machine that holds no task, so a link leaves no Box start to ask again.
func (*noteStore) TasksOn(context.Context, domain.RunnerID) ([]domain.Task, error) { return nil, nil }

func (s *noteStore) NoteSlots(_ context.Context, _ domain.RunnerID, slots int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slots = slots
	return nil
}

func (s *noteStore) NoteBox(_ context.Context, _ domain.RunnerID, image, content string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.box != [2]string{image, content}
	s.box = [2]string{image, content}
	return changed, nil
}

func (s *noteStore) NoteLayout(_ context.Context, _ domain.RunnerID, layout domain.MachineLayout) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.layout != layout
	s.layout = layout
	return changed, nil
}

func (s *noteStore) NoteUpdate(_ context.Context, _ domain.RunnerID, u domain.MachineUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = append(s.notes, u)
	return nil
}

// updateLink is a runner that answers update with refusal, or takes it when refusal is nil.
type updateLink struct {
	fakeLink
	refusal error
	got     []wire.Update
}

func (l *updateLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if u, ok := body.(wire.Update); ok {
		l.got = append(l.got, u)
		if l.refusal != nil {
			return nil, l.refusal
		}
	}
	return l.fakeLink.Open(ctx, op, body, out)
}

type fixedRelease struct {
	u    wire.Update
	note string
	ok   bool
}

func (f fixedRelease) Update(context.Context, Peer) (wire.Update, string, bool) {
	return f.u, f.note, f.ok
}

var offeredAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func offer(t *testing.T, r Releases, l Link) []domain.MachineUpdate {
	t.Helper()
	s := &noteStore{}
	c := NewControl(ControlConfig{Store: s, Releases: r, Clock: tasktest.NewClock(offeredAt), Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, log: c.cfg.Log}
	h.offerUpdate(context.Background(), Peer{ID: "r1", Build: "b1", OS: "linux", Arch: "amd64"})
	return s.notes
}

var b2 = wire.Update{Build: "b2", URL: "https://releases.example.org/v/b2.tar.gz", SHA256: "ab"}

var updating = domain.MachineUpdate{State: domain.UpdateUpdating, Build: "b2", Since: offeredAt}

func TestARunnerThatTakesTheUpdateShowsUpdatingFromBeforeTheOffer(t *testing.T) {
	l := &updateLink{}
	notes := offer(t, fixedRelease{u: b2, ok: true}, l)
	if len(l.got) != 1 || l.got[0].Build != "b2" || l.got[0].URL != b2.URL || len(notes) != 1 || notes[0] != updating {
		t.Fatalf("sent %+v, noted %+v", l.got, notes)
	}
}

func TestARefusedUpdateShowsTheRunnersReason(t *testing.T) {
	l := &updateLink{refusal: &wire.Error{Code: wire.CodeRefused, Msg: "the tarball of build b2 has sha256 cd, not ab"}}
	notes := offer(t, fixedRelease{u: b2, ok: true}, l)
	refused := domain.MachineUpdate{State: domain.UpdateRefused, Build: "b2", Reason: "the tarball of build b2 has sha256 cd, not ab"}
	if len(notes) != 2 || notes[0] != updating || notes[1] != refused {
		t.Fatalf("noted %+v", notes)
	}
}

func TestARunnerThatRefusedAsBusyIsOfferedTheUpdateAgainOnALaterTick(t *testing.T) {
	clock := tasktest.NewClock(offeredAt)
	c := NewControl(ControlConfig{Store: &noteStore{}, Releases: fixedRelease{u: b2, ok: true}, Clock: clock, Log: slog.New(slog.DiscardHandler)})
	l := &updateLink{refusal: &wire.Error{Code: wire.CodeBusy, Msg: "a task is still starting"}}
	h := &holding{c: c, id: "r1", peer: Peer{ID: "r1", Build: "b1", OS: "linux", Arch: "amd64"}, link: l, log: c.cfg.Log}
	h.offerUpdate(context.Background(), h.peer)
	h.retryUpdate(context.Background())
	h.wg.Wait()
	if len(l.got) != 1 {
		t.Fatalf("offered %d times before the retry was due", len(l.got))
	}
	clock.Advance(updateRetry)
	l.refusal = nil
	h.retryUpdate(context.Background())
	h.retryUpdate(context.Background())
	h.wg.Wait()
	if len(l.got) != 2 || l.got[1].Build != "b2" {
		t.Fatalf("offers after the retry was due: %+v", l.got)
	}
}

// updatingStore is a readStore whose machine has an update out.
type updatingStore struct{ readStore }

func (s updatingStore) Machine(ctx context.Context, id domain.RunnerID) (domain.Machine, error) {
	m, err := s.readStore.Machine(ctx, id)
	m.Update = updating
	return m, err
}

func TestAMachineWhoseUpdateIsOutIsGivenNoTask(t *testing.T) {
	k := newKeepRig(t)
	k.h.slots = 1
	k.h.c.cfg.Store = updatingStore{readStore{mem: k.mem}}
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	if err := k.h.place(ctx); err != nil {
		t.Fatal(err)
	}
	k.h.wg.Wait()
	if got := k.load("t1"); got.State != domain.Queued || k.link.count(wire.KindTaskStart) != 0 {
		t.Fatalf("the task is %s after %d starts, want it still waiting", got.State, k.link.count(wire.KindTaskStart))
	}
}

func TestNoUpdateDueSendsNothingAndShowsWhy(t *testing.T) {
	for _, want := range []domain.MachineUpdate{{}, {State: domain.UpdateRefused, Reason: "Not updated to b2: the release has no checksum for linux/amd64"}} {
		l := &updateLink{}
		notes := offer(t, fixedRelease{note: want.Reason}, l)
		if len(l.got) != 0 || len(notes) != 1 || notes[0] != want {
			t.Fatalf("sent %+v, noted %+v, want only %+v", l.got, notes, want)
		}
	}
}
