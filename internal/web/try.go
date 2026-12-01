package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// SpecTrier starts one task from the unsaved text of the home's spec file at path, as Run starts the saved spec, and
// saves nothing. Text that is no task spec fails with a *DraftError.
type SpecTrier interface {
	Try(ctx context.Context, path, text, input string, by domain.Person, sight domain.Sight) (task.Outcome, error)
}

// DraftError is text tried that does not read as a task spec.
type DraftError struct{ Problem string }

func (e *DraftError) Error() string { return "the text is not a task spec: " + e.Problem }

// tryView is the editor's Try: the repositories it offers, or with PullRequest a link to paste. Off hides it.
type tryView struct {
	Off         bool
	PullRequest bool
	Repos       []domain.Repo
}

func draftOf(t domain.Task) string { return string(t.DraftOf) }

// tryOf offers Try on a spec file of the home, on the repositories a Run of the saved spec would offer.
func (s *server) tryOf(ctx context.Context, f HomeFile) tryView {
	if s.deps.Try == nil || !strings.HasPrefix(f.Path, "tasks/") {
		return tryView{Off: true}
	}
	repos := s.repoMenu(ctx).Repos
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		return tryView{Repos: repos}
	}
	for _, sf := range files {
		if sf.File == f.Path && sf.Valid() {
			return tryView{PullRequest: sf.Spec.On.PullRequest != nil, Repos: runRepos(sf.Spec, repos)}
		}
	}
	return tryView{Repos: repos}
}

func (s *server) tryDraft(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return
	}
	p := r.PostForm.Get("path")
	if p == "" || path.Clean(p) != p || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "..") {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	out, err := s.deps.Try.Try(ctx, p, r.PostForm.Get("text"), r.PostForm.Get("input"), personOf(ctx), sightOf(ctx))
	var draft *DraftError
	if errors.As(err, &draft) {
		s.reply(w, r, http.StatusUnprocessableEntity, "This text is not a task spec yet: "+draft.Problem, task.Outcome{})
		return
	}
	if msg, status := runRefusal(err); status != 0 {
		s.reply(w, r, status, msg, task.Outcome{})
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	if !isHTMX(r) {
		s.reply(w, r, http.StatusOK, "", out)
		return
	}
	w.Header().Set("HX-Trigger", "task-started")
	render(w, r, http.StatusOK, tried(out.Task, fmt.Sprintf("Started task #%s on %s with your draft. Nothing is saved.", out.Task.ID, out.Task.Repo.Path)))
}
