package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SpecPauses keeps who paused which saved task. A paused saved task starts on no schedule and no pull request.
type SpecPauses interface {
	PauseTaskSpec(ctx context.Context, file string, p domain.SpecPause) error
	ResumeTaskSpec(ctx context.Context, file string) error
	TaskSpecPause(ctx context.Context, file string) (*domain.SpecPause, error)
}

var errHandOnly = errors.New("starts only by hand")

const msgHandOnly = "This saved task starts only by hand, so there is nothing to pause."

// startsByItself is true for a saved task a schedule or a pull request starts, the starts a pause stops.
func startsByItself(spec domain.TaskSpec) bool {
	return spec.On.PullRequest != nil || len(spec.On.Schedule) > 0
}

func (s *server) pauseTaskSpec(w http.ResponseWriter, r *http.Request)  { s.setPause(w, r, true) }
func (s *server) resumeTaskSpec(w http.ResponseWriter, r *http.Request) { s.setPause(w, r, false) }

// setPause pauses or resumes a saved task. A form post goes back to the saved task's page; a script gets the pause.
func (s *server) setPause(w http.ResponseWriter, r *http.Request, pause bool) {
	slug, file, ok := s.taskSpecFile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cur, err := s.deps.TaskSpecs.Current(ctx, file)
	switch {
	case err != nil:
		serverError(w, r, err)
		return
	case cur.Text == "":
		s.notFound(w, r)
		return
	}
	err = s.flipPause(ctx, file, cur.Text, pause)
	switch {
	case errors.Is(err, errHandOnly):
		refusal(w, r, http.StatusUnprocessableEntity, msgHandOnly)
	case err != nil:
		serverError(w, r, err)
	case !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"):
		http.Redirect(w, r, "/saved/"+slug, http.StatusSeeOther)
	default:
		s.pauseJSON(w, r, file)
	}
}

// flipPause pauses the saved task whose newest text is text, or resumes it. Only a saved task that starts by itself
// pauses.
func (s *server) flipPause(ctx context.Context, file, text string, pause bool) error {
	if !pause {
		return s.deps.Pauses.ResumeTaskSpec(ctx, file) //nolint:wrapcheck // the store names the file
	}
	if spec, err := s.deps.TaskSpecs.Check(text); err != nil || !startsByItself(spec) {
		return errHandOnly
	}
	return s.deps.Pauses.PauseTaskSpec(ctx, file, domain.SpecPause{By: personOf(ctx), At: s.now()}) //nolint:wrapcheck // the store names the file
}

func (s *server) pauseJSON(w http.ResponseWriter, r *http.Request, file string) {
	p, err := s.deps.Pauses.TaskSpecPause(r.Context(), file)
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := map[string]any{"paused": p != nil}
	if p != nil {
		out["by"], out["at"] = p.By, p.At
	}
	writeJSON(w, http.StatusOK, out)
}

// pauseLine is who paused a saved task and when, "Mia, 17 Dec".
func (s *server) pauseLine(ctx context.Context, p *domain.SpecPause) string {
	return s.namesOf(ctx, p.By).of(p.By) + ", " + p.At.Format("2 Jan")
}
