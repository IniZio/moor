package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// SpecRunner starts the tasks of a task spec by hand. Input is what the spec's events need: a pull request
// link for a spec with a pull request event, a pull request link or a repository for one that is also started by hand,
// and a repository for any other. Inputs the saved task does not allow fail with a *domain.InputsError.
// A repository the sight refuses a new task on fails with a *domain.CannotActError.
type SpecRunner interface {
	Run(ctx context.Context, spec, input string, by domain.Person, sight domain.Sight) (task.Outcome, error)
	RunWith(ctx context.Context, spec, input string, on domain.RunOn, by domain.Person, sight domain.Sight) (task.Outcome, error)
}

const (
	msgBadHarness = "That is not an agent name. Use 1 to 32 of a-z, 0-9 and -, such as claude."
	msgBadLink    = "Paste a pull request link, such as https://github.com/example-org/shop-web/pull/91."
	msgBadInput   = "Paste a pull request link, such as https://github.com/example-org/shop-web/pull/91, or pick a repository, such as example-org/shop-web."
	msgBadRepo    = "Pick a repository, such as example-org/shop-web. A link works too: https://github.com/example-org/shop-web, or one of its pull requests."
)

// runRefusal words why a Run was refused, with the status that goes with it. It gives 0 for an error that is not a refusal.
func runRefusal(err error) (string, int) {
	var denied *domain.NotAllowedError
	var cannot *domain.CannotActError
	var inputs *domain.InputsError
	var cannotRun *domain.StartRefusedError
	if m, ok := missingKey(err); ok {
		return missingKeyText(m), http.StatusConflict
	}
	switch {
	case errors.As(err, &cannotRun):
		return cannotRun.Error(), http.StatusUnprocessableEntity
	case errors.As(err, &inputs):
		return inputs.Error() + ".", http.StatusUnprocessableEntity
	case errors.As(err, &cannot):
		return cannot.Why, http.StatusForbidden
	case errors.Is(err, domain.ErrBadRunInput):
		return msgBadInput, http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrBadLink):
		return msgBadLink, http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrBadRepo):
		return msgBadRepo, http.StatusUnprocessableEntity
	case errors.As(err, &denied):
		if denied.BySpec {
			return string(denied.Repo.Path) + " is not under this saved task's repositories.", http.StatusUnprocessableEntity
		}
		return notAllowed(denied.Repo.Path), http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrBadHarness):
		return msgBadHarness, http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrNoSpec):
		return "No saved task has this name any more.", http.StatusNotFound
	case errors.Is(err, domain.ErrRunUnsupported):
		return "This portal cannot start that kind of Run yet.", http.StatusUnprocessableEntity
	}
	return "", 0
}

// readRun reads what a person typed into the Run form, from a JSON body or from the form htmx sends, which gives each
// input under its name after inputs.
func readRun(w http.ResponseWriter, r *http.Request) (input string, on domain.RunOn, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Input   string            `json:"input"`
			Harness string            `json:"harness"`
			HomeRef string            `json:"home_ref"`
			Inputs  map[string]string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "the body is not the JSON of a Run: an input, and inputs as an object of text values", http.StatusBadRequest)
			return "", on, false
		}
		return in.Input, domain.RunOn{Harness: strings.TrimSpace(in.Harness), HomeRef: in.HomeRef, Inputs: in.Inputs}, true
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return "", on, false
	}
	return r.PostForm.Get("input"), domain.RunOn{Harness: strings.TrimSpace(r.PostForm.Get("harness")), HomeRef: r.PostForm.Get("home_ref"), Inputs: formInputs(r.PostForm)}, true
}

// specNameOf reads the spec's name from the path, which chi leaves escaped when the request had its own escapes.
func specNameOf(r *http.Request) string {
	name := chi.URLParam(r, "name")
	if r.URL.RawPath != "" {
		if plain, err := url.PathUnescape(name); err == nil {
			return plain
		}
	}
	return name
}

func (s *server) runSpec(w http.ResponseWriter, r *http.Request) {
	input, on, ok := readRun(w, r)
	if !ok {
		return
	}
	if s.deps.Run == nil {
		http.Error(w, "this portal starts no saved task by hand", http.StatusNotFound)
		return
	}
	out, err := s.deps.Run.RunWith(r.Context(), specNameOf(r), input, on, personOf(r.Context()), sightOf(r.Context()))
	if refuseMissingKey(w, r, err) || inputsRefused(w, r, err, runInputs, on.Inputs) {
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
	if isHTMX(r) {
		w.Header().Set("HX-Trigger", "task-started")
	}
	s.reply(w, r, http.StatusOK, fmt.Sprintf("Started task #%s on %s.", out.Task.ID, out.Task.Repo.Path), out)
}
