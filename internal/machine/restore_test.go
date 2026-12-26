package machine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var savedAt = time.Date(2026, 12, 26, 10, 42, 0, 0, time.UTC)

// withSaved gives the reopened task's machine control a saved session of harness for t1, or none when harness is empty.
func withSaved(k *keepRig, harness string) domain.SessionFile {
	body := "{\"type\":\"user\"}\n"
	f := domain.SessionFile{Path: "projects/-workspace/abc.jsonl", Size: int64(len(body)), Sum: sha256.Sum256([]byte(body))}
	kept := &keptSessions{}
	if harness != "" {
		kept.m = map[domain.TaskID]domain.SavedSession{"t1": {Task: "t1", Harness: harness, Run: 1, Files: []domain.SessionFile{f}, SavedAt: savedAt}}
	}
	k.h.c.cfg.Sessions = &Sessions{Blobs: &memBlobs{}, Keep: kept.keep, Saved: kept.saved}
	return f
}

func (k *keptSessions) saved(_ context.Context, id domain.TaskID) (domain.SavedSession, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s, ok := k.m[id]
	return s, ok, nil
}

func (k *keepRig) noteDetails(id domain.TaskID, phase string) []string {
	var out []string
	for _, n := range k.mem.Events(id) {
		var d domain.NoteData
		if n.Kind == domain.KindNote && json.Unmarshal(n.Data, &d) == nil {
			if p, detail := domain.NotePhase(d.Text); p == phase {
				out = append(out, detail)
			}
		}
	}
	return out
}

// A reopened task's start on a runner that restores carries each saved file with an address that reads its own blob,
// and a note with the time the session was saved.
func TestAReopenedStartCarriesTheSavedSessionAndNotesWhenItWasSaved(t *testing.T) {
	k := reopenedRig(t, wire.Proto)
	f := withSaved(k, k.load("t1").Harness)
	k.placeOnce()
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want one", len(k.link.starts))
	}
	s := k.link.starts[0]
	want := wire.SessionGet{Path: f.Path, Size: f.Size, SHA256: f.Sum.String(), URL: "mem:" + domain.SessionBlobKey("t1", f.Sum)}
	if s.Session == nil || len(s.Session.Files) != 1 || s.Session.Files[0].Path != want.Path || s.Session.Files[0].Size != want.Size ||
		s.Session.Files[0].SHA256 != want.SHA256 || s.Session.Files[0].URL != want.URL {
		t.Fatalf("the start carries %+v, want %+v", s.Session, want)
	}
	if s.Handover == "" {
		t.Error("the start carries no summary beside the session")
	}
	if got := k.noteDetails("t1", domain.PhaseSessionResume); len(got) != 1 || got[0] != savedAt.Format(time.RFC3339) {
		t.Errorf("resume notes %q, want one with the saved time", got)
	}
}

// A runner before restore decodes strictly, so its start carries no session: it starts on the summary, as today, and one
// note says why in words.
func TestAnOlderRunnersReopenedStartCarriesNoSessionAndANoteSaysSo(t *testing.T) {
	k := reopenedRig(t, wire.ProtoSession)
	withSaved(k, k.load("t1").Harness)
	k.placeOnce()
	if len(k.link.starts) != 1 || k.link.starts[0].Session != nil || k.link.starts[0].Handover == "" {
		t.Fatalf("starts %+v, want one with the summary and no session", k.link.starts)
	}
	got := k.noteDetails("t1", domain.PhaseSessionNotResumed)
	if len(got) != 1 || !strings.Contains(got[0], "its machine's runner is too old to put it back") {
		t.Fatalf("notes %q, want one that names the old runner", got)
	}
	if n := len(k.noteDetails("t1", domain.PhaseSessionResume)); n != 0 {
		t.Errorf("%d resume notes for a start with no session", n)
	}
}

// With no saved session, or one another agent saved, the start carries none and nothing is noted: the summary is the
// start as it was before sessions were saved.
func TestAReopenedStartWithNoSessionOfItsAgentCarriesNoneAndNotesNothing(t *testing.T) {
	for _, harness := range []string{"", "grok-other"} {
		k := reopenedRig(t, wire.Proto)
		withSaved(k, harness)
		k.placeOnce()
		if len(k.link.starts) != 1 || k.link.starts[0].Session != nil {
			t.Fatalf("saved by %q: starts %+v, want one with no session", harness, k.link.starts)
		}
		if n := len(k.noteDetails("t1", domain.PhaseSessionResume)) + len(k.noteDetails("t1", domain.PhaseSessionNotResumed)); n != 0 {
			t.Errorf("saved by %q: %d session notes", harness, n)
		}
	}
}
