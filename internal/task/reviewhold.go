package task

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// exitAccepts accepts the version a running task with a review prompt holds when its session ends: the first, which
// waits for its review, or the newest its agent published since its previous turn ended, which holdsForReview kept.
func (s *Service) exitAccepts(ctx context.Context, e env, t domain.Task) (decision, bool, error) {
	if t.State != domain.Running || t.ReviewPrompt == "" {
		return decision{}, false, nil
	}
	versions, err := s.store.Versions(ctx, t.ID)
	if err != nil {
		return decision{}, false, fmt.Errorf("load versions of %s: %w", t.ID, err)
	}
	versions = domain.MainVersions(versions)
	if len(versions) == 1 {
		d, err := e.accept(t, versions[0], "session ended after the first version", sessionOver)
		return d, true, err
	}
	v, held, err := s.heldVersion(ctx, e, t, versions)
	if err != nil || !held {
		return decision{}, false, err
	}
	d, err := e.accept(t, v, publishedReason(v.N), sessionOver)
	return d, true, err
}

// heldVersion is the newest of the main versions of a task that holdsForReview, when its agent published it after the
// task's previous turn ended, and false when it published none since. The row order decides, as a clock that has not
// moved gives a version and a turn the same time.
func (s *Service) heldVersion(ctx context.Context, e env, t domain.Task, main []domain.ResultVersion) (domain.ResultVersion, bool, error) {
	if len(main) < 2 || !e.holdsForReview(t) {
		return domain.ResultVersion{}, false, nil
	}
	prev, _, err := s.store.NewestNote(ctx, t.ID, domain.PhaseTurn)
	if err != nil {
		return domain.ResultVersion{}, false, fmt.Errorf("look for the previous turn of %s: %w", t.ID, err)
	}
	newest := main[len(main)-1]
	found, err := s.rowAfter(ctx, t.ID, prev.Seq, func(r domain.EventRow) bool { return publishes(r, newest.N) })
	return newest, found, err
}

// publishes tells whether r is the row that published version n.
func publishes(r domain.EventRow, n int) bool {
	var d domain.PublishedData
	return r.Kind == domain.KindPublished && json.Unmarshal(r.Data, &d) == nil && d.Version == n
}

// rowAfter tells whether any row of the task after seq after is one match picks.
func (s *Service) rowAfter(ctx context.Context, id domain.TaskID, after int64, match func(domain.EventRow) bool) (bool, error) {
	const page = 500
	for {
		rows, err := s.store.EventsAfter(ctx, id, after, page)
		if err != nil {
			return false, fmt.Errorf("read the rows of %s after %d: %w", id, after, err)
		}
		if slices.ContainsFunc(rows, match) {
			return true, nil
		}
		if len(rows) < page {
			return false, nil
		}
		after = rows[len(rows)-1].Seq
	}
}

// acceptHeld accepts the version v a turn kept, after the rows noted, whose last is the turn's note.
func (e env) acceptHeld(noted decision, v domain.ResultVersion) (decision, error) {
	last := len(noted.rows) - 1
	d, err := e.accept(noted.task, v, publishedReason(v.N), noted.rows[last])
	d.rows = append(noted.rows[:last:last], d.rows...)
	return d, err
}
