package machine

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// sessionGetLife is how long the address of a saved file reads it: the start's containers come up, then the runner
// fetches every file before the agent starts.
const sessionGetLife = 15 * time.Minute

// offerSession puts the agent's saved session in the start of a reopened task, beside its summary, for a runner that
// puts it back, and notes when it was saved. A session it cannot offer leaves the start on the summary, with a note
// that says why; a task with no saved session of its agent notes nothing.
func (h *holding) offerSession(ctx context.Context, t domain.Task, s *wire.TaskStart) {
	ss := h.c.cfg.Sessions
	if ss == nil || ss.Saved == nil {
		return
	}
	saved, found, err := ss.Saved(ctx, t.ID)
	switch {
	case err != nil:
		h.log.Warn("read the saved session", "task", t.ID, "err", err)
		h.unresumed(ctx, t, "moor could not read it")
		return
	case !found || saved.Harness != t.Harness:
		return
	case h.proto < wire.ProtoRestore:
		h.unresumed(ctx, t, "its machine's runner is too old to put it back")
		return
	}
	files := make([]wire.SessionGet, 0, len(saved.Files))
	for _, f := range saved.Files {
		get, err := ss.Blobs.PresignGet(ctx, domain.SessionBlobKey(t.ID, f.Sum), sessionGetLife)
		if err != nil {
			h.log.Warn("address a saved session file", "task", t.ID, "err", err)
			h.unresumed(ctx, t, "moor could not reach where it is kept")
			return
		}
		files = append(files, wire.SessionGet{Path: f.Path, Size: f.Size, SHA256: f.Sum.String(), URL: get.URL, Header: get.Header})
	}
	s.Session = &wire.SessionRestore{Files: files}
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseSessionResume, saved.SavedAt.UTC().Format(time.RFC3339))})
}

func (h *holding) unresumed(ctx context.Context, t domain.Task, why string) {
	h.report(ctx, t.ID, task.Report{Kind: task.Noted, Run: t.Run, Text: domain.NoteText(domain.PhaseSessionNotResumed, domain.UnresumedWords(t.Harness, why))})
}
