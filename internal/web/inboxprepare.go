package web

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/IniZio/moor/internal/domain"
)

// prepareFailures lists the repositories whose Prepare failed with no state ready or under way, that the person can
// press Prepare now on, each with the Prepare task that failed. A failure with no task, or one that cannot be read, is
// left out: the repository's own page still shows it.
func (s *server) prepareFailures(ctx context.Context) []domain.PrepareFailure {
	if s.deps.Repositories == nil || s.deps.Tasks == nil {
		return nil
	}
	all, err := s.seenRepositories(ctx)
	if err != nil {
		log.Printf("prepare failures in the inbox: %v", err)
		return nil
	}
	sight := sightOf(ctx)
	var out []domain.PrepareFailure
	for _, info := range all {
		row := info.PrepareFailure()
		if row == nil || row.Task == "" || sight.StartRefusal(info.Repo) != "" {
			continue
		}
		t, err := s.deps.Tasks.Load(ctx, row.Task)
		if err != nil {
			log.Printf("prepare task %s in the inbox: %v", row.Task, err)
			continue
		}
		out = append(out, domain.PrepareFailure{Task: t, Row: *row})
	}
	return out
}

// fillPrepare sets the card of a failed Prepare: the repository and why it failed, with Retry beside the way to the task.
func fillPrepare(c *inboxCard, it domain.InboxItem) {
	c.Title, c.Glyph, c.Act = "Prepare failed", "failed", actPrepare
	c.Head, c.Body = "Prepare failed on "+string(it.Task.Repo.Path), firstLine(it.Prepare.Failure)
	c.Source, c.SourceHref = "", ""
}

// inboxPrepare is Retry on a failed Prepare: Prepare now of its repository, which the row leaves once a Prepare is
// under way again.
func (s *server) inboxPrepare(w http.ResponseWriter, r *http.Request) {
	if s.deps.Repositories == nil || s.deps.Tasks == nil {
		s.notFound(w, r)
		return
	}
	t, err := s.loadSeen(r.Context(), sightOf(r.Context()), taskID(r))
	switch {
	case errors.Is(err, domain.ErrNotFound) || err == nil && t.Prepare == nil:
		s.notFound(w, r)
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	if why := sightOf(r.Context()).StartRefusal(t.Repo); why != "" {
		inboxRefused(w, r, http.StatusForbidden, why)
		return
	}
	q, err := s.deps.Repositories.BuildNow(r.Context(), t.Repo, personOf(r.Context()))
	if why := buildRefusal(t.Repo, err); why != "" {
		inboxRefused(w, r, http.StatusConflict, why)
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	s.inboxSettled(w, r, func(it domain.InboxItem) bool { return it.Kind == domain.InboxPrepare && it.Task.Repo == t.Repo },
		inboxSettle{Key: "prepare-" + string(t.ID), Line: "Preparing again", Msg: builtText(q)})
}
