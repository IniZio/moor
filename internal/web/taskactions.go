package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// TaskActions is what a person does to a task from its Run page.
type TaskActions interface {
	Cancel(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	End(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// RetryAs starts the re-run on harness, or the old task's when it is empty.
	RetryAs(ctx context.Context, newID, oldID domain.TaskID, by domain.Person, harness string) (task.Outcome, error)
	// Steer is typing to the task. It is refused on one that cannot take it. A done task reopens once its agent starts
	// a turn, not on the keys themselves.
	Steer(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// PersonWantsSlot has a task that gave up its machine slot wait to get it back, as a person sent an answer again. It
	// changes nothing on any other task.
	PersonWantsSlot(ctx context.Context, id domain.TaskID) (task.Outcome, error)
	// Reopen puts an ended task whose containers are gone back in the queue with d held for its start.
	Reopen(ctx context.Context, id domain.TaskID, d domain.MessageData) (task.Outcome, error)
}

// MessageRecorder adds a line of a task's conversation to its stream.
type MessageRecorder interface {
	RecordMessage(ctx context.Context, id domain.TaskID, d domain.MessageData) (task.Outcome, error)
}

// act runs an action on the task the path names. A task the action cannot change gets a 409 and the words in
// refused, which the page shows as a toast.
func (s *server) act(w http.ResponseWriter, r *http.Request, do func(context.Context, domain.TaskID) (task.Outcome, error), done, refused func(task.Outcome) string) {
	id := domain.TaskID(chi.URLParam(r, "id"))
	out, err := do(r.Context(), id)
	if refuseMissingKey(w, r, err) {
		return
	}
	var cannotRun *domain.StartRefusedError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case errors.As(err, &cannotRun):
		s.reply(w, r, http.StatusUnprocessableEntity, cannotRun.Error(), out)
	case errors.Is(err, domain.ErrRefused):
		s.reply(w, r, http.StatusConflict, refused(out), out)
	case errors.Is(err, domain.ErrBadHarness):
		s.reply(w, r, http.StatusUnprocessableEntity, msgBadHarness, out)
	case err != nil:
		serverError(w, r, err)
	default:
		s.reply(w, r, http.StatusOK, done(out), out)
	}
}

// reply answers a page with a toast and anything else with the task in JSON.
func (s *server) reply(w http.ResponseWriter, r *http.Request, status int, msg string, out task.Outcome) {
	if !isHTMX(r) {
		body := map[string]any{"task": jsonTaskOf(domain.TaskListing{Task: out.Task}, s.namesOf(r.Context(), out.Task.StartedBy))}
		if status != http.StatusOK {
			body = map[string]any{"error": msg}
		}
		writeJSON(w, status, body)
		return
	}
	if status != http.StatusOK {
		toastRefused(w, r, status, msg)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, status, toastResponse(toastOK, msg))
}

// The words of the Stop and End buttons, which the person tools say as the page does.
const (
	msgStopped     = "Stopped."
	msgStopRefused = "The task has already finished."
	msgEnded       = "Ended. The task is done."
	msgEndRefused  = "Only a running task that a person started can be ended."
)

func (s *server) stopTask(w http.ResponseWriter, r *http.Request) {
	s.act(w, r, s.deps.Act.Cancel,
		func(task.Outcome) string { return msgStopped },
		func(task.Outcome) string { return msgStopRefused })
}

func (s *server) endTask(w http.ResponseWriter, r *http.Request) {
	s.act(w, r, s.deps.Act.End,
		func(task.Outcome) string { return msgEnded },
		func(task.Outcome) string { return msgEndRefused })
}

type Reposter interface {
	Repost(ctx context.Context, id domain.TaskID) (task.Outcome, error)
}

// repostTask answers once the post is made or failed, which a slow GitHub can hold past the server's timeout.
func (s *server) repostTask(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(noDeadline)
	refused := "This task has no comment left to post, or a newer task replaced it. Re-run starts it again."
	repost := func(ctx context.Context, id domain.TaskID) (task.Outcome, error) {
		out, err := s.deps.Reposts.Repost(ctx, id)
		if err == nil {
			return out, nil
		}
		if failed, ok := errors.AsType[*domain.SourceError](err); ok {
			refused = "The comment could not be posted: " + failed.Reason + ". Try again later."
			err = errors.Join(domain.ErrRefused, err)
		}
		return out, fmt.Errorf("post the answer of %s again: %w", id, err)
	}
	s.act(w, r, repost, func(task.Outcome) string { return "Posted. The task is done." }, func(task.Outcome) string { return refused })
}

// reRunRefused is the toast for a task that has not ended.
const reRunRefused = "Only a task that has ended can be re-run."

// reRunSpec runs an ended event task's spec again on the same pull request or repository, with the inputs it was given
// by name, as a Run by the person who pressed Re-run. Run reads the spec and the pull request's head afresh, so the new
// task follows the home and the branch and replays no old prompt.
func (s *server) reRunSpec(w http.ResponseWriter, r *http.Request, old domain.Task) {
	if old.State.Live() {
		s.reply(w, r, http.StatusConflict, reRunRefused, task.Outcome{})
		return
	}
	input, where := s.runInputOf(old)
	on := domain.RunOn{Harness: s.reHarness(r, old), Inputs: domain.EventInputs(old.Event.Context)}
	out, err := s.deps.Run.RunWith(r.Context(), string(old.Spec.Name), input, on, personOf(r.Context()), sightOf(r.Context()))
	if refuseMissingKey(w, r, err) {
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
	s.reply(w, r, http.StatusOK, fmt.Sprintf("Started task #%s on %s.", out.Task.ID, where), out)
}

// reHarness is the launcher a re-run asks for: the one typed beside Re-run, else the old task's.
func (s *server) reHarness(r *http.Request, old domain.Task) string {
	if h := strings.TrimSpace(r.FormValue("harness")); h != "" {
		return h
	}
	return old.Harness
}

// runInputOf is what the person gave Run for the task: the link its event's source reads, else the repository. Where
// words it for the toast, as a pull request when the event is one and the repository otherwise.
func (s *server) runInputOf(t domain.Task) (input, where string) {
	where = string(t.Repo.Path)
	text, ok := s.readEvent(t)
	if !ok || text.URL == "" {
		return t.Repo.String(), where
	}
	if strings.HasPrefix(text.Subject, "pull request") {
		where = text.Subject
	}
	return text.URL, where
}

func (s *server) retryTask(w http.ResponseWriter, r *http.Request) {
	old := domain.TaskID(chi.URLParam(r, "id"))
	if t, err := s.deps.Tasks.Load(r.Context(), old); err == nil && t.Event != nil && t.Spec != nil && s.deps.Run != nil {
		s.reRunSpec(w, r, t)
		return
	}
	if t, err := s.deps.Tasks.Load(r.Context(), old); err == nil && t.Prepare != nil {
		s.reply(w, r, http.StatusConflict, "Press Prepare now on the page of "+string(t.Repo.Path)+" to prepare it again.", task.Outcome{})
		return
	}
	if t, err := s.deps.Tasks.Load(r.Context(), old); err == nil && t.Host != "" {
		var refused *startRefusal
		if _, err := s.askedHost(r.Context(), string(t.Host)); errors.As(err, &refused) {
			s.reply(w, r, http.StatusConflict, "The host this task asked for was removed. Start a new task.", task.Outcome{})
			return
		}
	}
	id, err := s.deps.Tasks.NextTaskID(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	s.act(w, r, func(ctx context.Context, _ domain.TaskID) (task.Outcome, error) {
		return s.deps.Act.RetryAs(ctx, id, old, personOf(ctx), strings.TrimSpace(r.FormValue("harness")))
	},
		func(out task.Outcome) string {
			return fmt.Sprintf("Started task #%s with the same prompt and repository.", out.Task.ID)
		},
		func(task.Outcome) string { return reRunRefused })
}
