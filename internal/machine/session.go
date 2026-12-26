package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Sessions saves a task's agent session to Blobs, under keys no other save writes, then its one record by Keep, which
// writes it unless the record holds a newer run's and says whether it wrote.
type Sessions struct {
	Blobs domain.BlobStore
	Keep  func(ctx context.Context, s domain.SavedSession) (bool, error)
	// Saved reads the task's saved session, false when it has none.
	Saved func(ctx context.Context, id domain.TaskID) (domain.SavedSession, bool, error)
}

// sessionWait is how long a save may hold a launch's containers back.
const sessionWait = time.Minute

const sessionUploadLife = 15 * time.Minute

// unsavedWords is what the task's rows say of a save that failed for a reason the runner's log keeps.
const unsavedWords = "moor could not save the agent's session before its containers went; a message later gives the agent a written summary instead"

// mayGo tells whether launch f's containers may go: no save of its session runs, and want, whether its session is
// to be saved, is false or its save ended. A save already running holds the containers whatever want says, since a
// task reopened meanwhile may be claimed by another machine. The first ask that wants a save starts it beside the
// tick, which never waits on it; the tick after it ends lets the containers go. A launch is saved once on a link, so
// a release sent again saves nothing again.
func (h *holding) mayGo(ctx context.Context, t domain.Task, f wire.Fence, want bool) bool {
	if h.c.cfg.Sessions == nil || h.proto < wire.ProtoSession {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	saving, seen := h.sessionSaves[f]
	if seen || !want {
		return !saving
	}
	if h.sessionSaves == nil {
		h.sessionSaves = map[wire.Fence]bool{}
	}
	h.sessionSaves[f] = true
	h.wg.Go(func() {
		h.saveSession(ctx, t, f)
		h.mu.Lock()
		h.sessionSaves[f] = false
		h.mu.Unlock()
	})
	return false
}

// forgetSaves drops the ended saves of launches the runner no longer lists.
func (h *holding) forgetSaves(listed []wire.ListedTask) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for f, saving := range h.sessionSaves {
		if !saving && !slices.ContainsFunc(listed, func(lt wire.ListedTask) bool { return lt.Fence == f }) {
			delete(h.sessionSaves, f)
		}
	}
}

// saveSession saves the session of launch f; a failure is noted once on the task, its cause in the log. A save the
// link's end cut writes no row, since the next link saves the launch again.
func (h *holding) saveSession(ctx context.Context, t domain.Task, f wire.Fence) {
	saveCtx, cancel := context.WithTimeout(ctx, sessionWait)
	err := h.trySave(saveCtx, h.c.cfg.Sessions, t, f)
	cancel()
	if err == nil {
		return
	}
	reason := unsavedWords
	var refused sessionRefused
	switch {
	case errors.As(err, &refused):
		reason = string(refused)
	case errors.Is(err, context.DeadlineExceeded):
		reason = fmt.Sprintf("saving the agent's session took longer than %v, so its containers went without it", sessionWait)
	}
	h.log.Warn("the agent's session was not saved", "task", t.ID, "run", f.Run, "err", err)
	select {
	case <-h.link.Done():
		return
	default:
	}
	if _, err := h.c.cfg.Tasks.SessionNotSaved(ctx, t.ID, reason); err != nil {
		h.log.Warn("note the session not saved", "task", t.ID, "err", err)
	}
}

// sessionRefused is why moor does not save a session, in words for the task's rows.
type sessionRefused string

func (e sessionRefused) Error() string { return string(e) }

// trySave uploads the session's files under keys by their content, then writes the record, last: until it is written the
// record names the earlier save, whose bytes no upload touched.
func (h *holding) trySave(ctx context.Context, s *Sessions, t domain.Task, f wire.Fence) error {
	var got wire.SessionScanned
	if err := call(ctx, h.link, wire.KindSessionScan, wire.SessionScan{Fence: f, Harness: t.Harness}, &got); err != nil {
		return fmt.Errorf("list the agent's session: %w", err)
	}
	if len(got.Files) == 0 {
		return nil
	}
	saved := domain.SavedSession{Task: t.ID, Harness: t.Harness, Run: f.Run, SavedAt: h.c.cfg.Clock.Now().UTC()}
	var err error
	if saved.Files, err = sessionFiles(got.Files); err != nil {
		return err
	}
	puts, err := presigned(ctx, s.Blobs, t.ID, saved.Files)
	if err != nil {
		return err
	}
	if err := call(ctx, h.link, wire.KindSessionUpload, wire.SessionUpload{Fence: f, Harness: t.Harness, Puts: puts}, nil); err != nil {
		return fmt.Errorf("upload the agent's session: %w", err)
	}
	wrote, err := s.Keep(ctx, saved)
	if err != nil {
		return fmt.Errorf("keep the record of the agent's session: %w", err)
	}
	if !wrote {
		h.log.Info("a newer run's session is saved, so this one's is not recorded", "task", t.ID, "run", f.Run)
	}
	return nil
}

// sessionFiles are the files a scan found, refused in words for the task's rows when moor does not save them.
func sessionFiles(scanned []wire.SharedFile) ([]domain.SessionFile, error) {
	files := make([]domain.SessionFile, 0, len(scanned))
	for _, sf := range scanned {
		var sum domain.BlobSum
		if err := sum.UnmarshalText([]byte(sf.SHA256)); err != nil {
			return nil, fmt.Errorf("the runner gave %s no sha256: %w", sf.Path, err)
		}
		files = append(files, domain.SessionFile{Path: sf.Path, Size: sf.Size, Sum: sum})
	}
	if err := domain.CheckSession(files); err != nil {
		return nil, sessionRefused(strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": "))
	}
	return files, nil
}

func presigned(ctx context.Context, blobs domain.BlobStore, id domain.TaskID, files []domain.SessionFile) ([]wire.ResultPut, error) {
	puts := make([]wire.ResultPut, 0, len(files))
	for _, sf := range files {
		up, err := blobs.PresignPut(ctx, domain.SessionBlobKey(id, sf.Sum), sf.Size, sf.Sum, sessionUploadLife)
		if err != nil {
			return nil, fmt.Errorf("address the upload of %s: %w", sf.Path, err)
		}
		puts = append(puts, wire.ResultPut{Path: sf.Path, Size: sf.Size, URL: up.URL, Header: up.Header})
	}
	return puts, nil
}
