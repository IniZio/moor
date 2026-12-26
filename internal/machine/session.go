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

// Sessions saves a task's agent session to Blobs and its one record by Keep, which gives the record it replaced.
type Sessions struct {
	Blobs domain.BlobStore
	Keep  func(ctx context.Context, s domain.SavedSession) (domain.SavedSession, bool, error)
	Wait  time.Duration
}

// DefaultSessionWait is how long a save may hold a release back when Wait is zero.
const DefaultSessionWait = time.Minute

const sessionUploadLife = 15 * time.Minute

// saveSession saves the session of launch f before its containers go; a failure is noted once and the release goes on.
func (h *holding) saveSession(ctx context.Context, t domain.Task, f wire.Fence) {
	s := h.c.cfg.Sessions
	if s == nil || h.proto < wire.ProtoSession {
		return
	}
	wait := s.Wait
	if wait <= 0 {
		wait = DefaultSessionWait
	}
	saveCtx, cancel := context.WithTimeout(ctx, wait)
	err := h.trySave(saveCtx, s, t, f)
	cancel()
	if err == nil {
		return
	}
	reason := strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ")
	if errors.Is(err, context.DeadlineExceeded) {
		reason = fmt.Sprintf("saving the agent's session took longer than %v, so its containers went without it", wait)
	}
	h.log.Warn("the agent's session was not saved", "task", t.ID, "run", f.Run, "err", err)
	if _, err := h.c.cfg.Tasks.SessionNotSaved(ctx, t.ID, reason); err != nil {
		h.log.Warn("note the session not saved", "task", t.ID, "err", err)
	}
}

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
	was, had, err := s.Keep(ctx, saved)
	if err != nil {
		return fmt.Errorf("keep the record of the agent's session: %w", err)
	}
	if had {
		h.dropStale(ctx, s, t.ID, was.Files, saved.Files)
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
	return files, domain.CheckSession(files) //nolint:wrapcheck // its words go to the task's rows as they are
}

func presigned(ctx context.Context, blobs domain.BlobStore, id domain.TaskID, files []domain.SessionFile) ([]wire.ResultPut, error) {
	puts := make([]wire.ResultPut, 0, len(files))
	for _, sf := range files {
		up, err := blobs.PresignPut(ctx, domain.SessionBlobKey(id, sf.Path), sf.Size, sf.Sum, sessionUploadLife)
		if err != nil {
			return nil, fmt.Errorf("address the upload of %s: %w", sf.Path, err)
		}
		puts = append(puts, wire.ResultPut{Path: sf.Path, Size: sf.Size, URL: up.URL, Header: up.Header})
	}
	return puts, nil
}

// dropStale deletes the blobs of the files an earlier save named that the new one does not.
func (h *holding) dropStale(ctx context.Context, s *Sessions, id domain.TaskID, was, now []domain.SessionFile) {
	for _, f := range was {
		if slices.ContainsFunc(now, func(n domain.SessionFile) bool { return n.Path == f.Path }) {
			continue
		}
		if err := s.Blobs.Delete(ctx, domain.SessionBlobKey(id, f.Path)); err != nil {
			h.log.Warn("delete a session file no save names", "task", id, "path", f.Path, "err", err)
		}
	}
}
