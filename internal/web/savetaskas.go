package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

const (
	msgNoOwnSpec = "This task has no stored copy of its saved task, so there is nothing to save."
	msgBadSlug   = "A saved task's name is lowercase letters, digits and dashes."
)

// takenText is the refusal of a slug that has a row, which the page words with the slug as a link.
func takenText(slug string) string { return slug + takenRest }

const takenRest = " is already a saved task, so pick another name."

// readSlug reads the name a person gave the saved task, from a JSON body or from the form htmx sends.
func readSlug(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Slug string `json:"slug"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "the body is not the JSON of a name for the saved task", http.StatusBadRequest)
			return "", false
		}
		return body.Slug, true
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return "", false
	}
	return r.PostForm.Get("slug"), true
}

// saveTaskAs saves the newest text of a task's own spec as version 1 of a new saved task, and goes to it.
func (s *server) saveTaskAs(w http.ResponseWriter, r *http.Request) {
	t, ok := s.seenTask(w, r, sightOf(r.Context()))
	if !ok {
		return
	}
	slug, ok := readSlug(w, r)
	if !ok {
		return
	}
	_, err := s.deps.TaskSpecs.SaveAs(r.Context(), t.ID, slug, personOf(r.Context()))
	var invalid *domain.InvalidSettingsError
	var taken *domain.SpecExistsError
	switch {
	case err == nil:
		s.savedAs(w, r, slug)
	case errors.Is(err, domain.ErrNoOwnSpec):
		saveAsRefusal(w, r, http.StatusConflict, msgNoOwnSpec, nil)
	case errors.Is(err, domain.ErrBadTaskSpec):
		saveAsRefusal(w, r, http.StatusUnprocessableEntity, msgBadSlug, nil)
	case errors.As(err, &taken):
		s.takenSlug(w, r, taken.Slug)
	case errors.As(err, &invalid):
		saveAsRefusal(w, r, http.StatusUnprocessableEntity, notValidText(invalid.Problems), map[string]any{"errors": problemsJSON(invalid.Problems)})
	default:
		serverError(w, r, err)
	}
}

// notValidText is the refusal of a text a saved task's check refuses, in the check's words.
func notValidText(problems []domain.SettingsProblem) string {
	words := make([]string, len(problems))
	for i, p := range problems {
		words[i] = p.Message
	}
	return "Not saved. As a saved task this text is refused: " + strings.Join(words, "; ")
}

func savedTaskURL(slug string) string { return "/task-specs/" + slug }

func (s *server) savedAs(w http.ResponseWriter, r *http.Request, slug string) {
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", savedTaskURL(slug))
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slug": slug, "url": savedTaskURL(slug), "version": 1})
}

func (s *server) takenSlug(w http.ResponseWriter, r *http.Request, slug string) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": takenText(slug), "url": savedTaskURL(slug)})
		return
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, http.StatusConflict, takenToast(slug))
}

// saveAsRefusal answers a page with a toast that leaves it as it is, and anything else with the words in JSON.
func saveAsRefusal(w http.ResponseWriter, r *http.Request, status int, msg string, more map[string]any) {
	if !isHTMX(r) {
		body := map[string]any{"error": msg}
		for k, v := range more {
			body[k] = v
		}
		writeJSON(w, status, body)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, status, toastResponse(msg))
}
