package machine

import (
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// noteStore records each update note a machine row gets.
type noteStore struct {
	Store
	mu    sync.Mutex
	notes []string
	box   [2]string
}

func (s *noteStore) NoteBox(_ context.Context, _ domain.RunnerID, image, content string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.box != [2]string{image, content}
	s.box = [2]string{image, content}
	return changed, nil
}

func (s *noteStore) NoteUpdate(_ context.Context, _ domain.RunnerID, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = append(s.notes, note)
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

func offer(t *testing.T, r Releases, l Link) []string {
	t.Helper()
	s := &noteStore{}
	c := NewControl(ControlConfig{Store: s, Releases: r, Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, log: c.cfg.Log}
	h.offerUpdate(context.Background(), Peer{ID: "r1", Build: "b1", OS: "linux", Arch: "amd64"})
	return s.notes
}

var b2 = wire.Update{Build: "b2", URL: "https://releases.example.org/v/b2.tar.gz", SHA256: "ab"}

func TestARunnerThatTakesTheUpdateShowsUpdating(t *testing.T) {
	l := &updateLink{}
	notes := offer(t, fixedRelease{u: b2, ok: true}, l)
	if len(l.got) != 1 || l.got[0].Build != "b2" || l.got[0].URL != b2.URL || len(notes) != 1 || notes[0] != "Updating to b2" {
		t.Fatalf("sent %+v, noted %q", l.got, notes)
	}
}

func TestARefusedUpdateShowsTheRunnersReason(t *testing.T) {
	l := &updateLink{refusal: &wire.Error{Code: wire.CodeRefused, Msg: "the tarball of build b2 has sha256 cd, not ab"}}
	notes := offer(t, fixedRelease{u: b2, ok: true}, l)
	if len(notes) != 1 || notes[0] != "Not updated to b2: the tarball of build b2 has sha256 cd, not ab" {
		t.Fatalf("noted %q", notes)
	}
}

func TestNoUpdateDueSendsNothingAndShowsWhy(t *testing.T) {
	for _, note := range []string{"", "Not updated to b2: the release has no checksum for linux/amd64"} {
		l := &updateLink{}
		notes := offer(t, fixedRelease{note: note}, l)
		if len(l.got) != 0 || len(notes) != 1 || notes[0] != note {
			t.Fatalf("sent %+v, noted %q, want only %q", l.got, notes, note)
		}
	}
}
