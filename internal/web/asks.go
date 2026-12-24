package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// Asks keeps the questions a task's agent puts to a person. Ask fails with domain.ErrBadToken for a token that is not
// the task's own, and with domain.ErrRefused for a task that no longer runs.
type Asks interface {
	Ask(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error)
	List(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
	// Answer answers as by, whose sight bounds what an Apply of a task spec proposal may grant.
	Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error)
	Supersede(ctx context.Context, id domain.TaskID, token string) error
	// Propose opens the change of the files on a branch of the home and keeps it as the ask in, which never waits. The
	// desk's ask route also keeps a change of the repository spec with it, as the ask in whose key it names.
	Propose(ctx context.Context, id domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error)
	// RepoSpec is the newest spec of the task's repository, which its agent proposes a change over with Propose and
	// a domain.SpecChange.
	RepoSpec(ctx context.Context, id domain.TaskID, token string) (domain.SettingsVersion, error)
	// Claim takes an answer due or failed for typing, so one caller types it, and refuses one taken already.
	Claim(ctx context.Context, id domain.TaskID, ask int64) (domain.Ask, error)
	// TaskSpec is the newest version of the task's spec, the saved spec it started from or its own, which its agent
	// proposes a change over with ProposeTaskSpec, whose in.Spec holds the whole new text.
	TaskSpec(ctx context.Context, id domain.TaskID, token string) (domain.StoredSpec, error)
	ProposeTaskSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error)
	// ProposeRepoSpec keeps the task's agent's change of its repository spec, which in.Spec holds whole or as edits, as
	// an ask over the newest version. A task a Try measures keeps it apart, over the version the task started under.
	ProposeRepoSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error)
	// ProposeSettings keeps the task's agent's change of the organisation settings, which in.Spec holds whole or as
	// edits, as an ask over the newest version. A task a Try measures keeps it apart, over the version the task started under.
	ProposeSettings(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error)
	// ProposeTaskless keeps a person's agent's change of the saved task or the organisation settings in in.Spec.File, as
	// an ask with no task.
	ProposeTaskless(ctx context.Context, in domain.Ask) (domain.Ask, error)
	// Deliver keeps how typing an answered ask's answer into the agent's terminal went.
	Deliver(ctx context.Context, id domain.TaskID, ask int64, d domain.AnswerDelivery, why string) (domain.Ask, error)
}

type jsonAsk struct {
	ID         int64           `json:"id"`
	Key        string          `json:"key"`
	Kind       string          `json:"kind"`
	Text       string          `json:"text"`
	Options    []string        `json:"options"`
	Created    time.Time       `json:"created"`
	Answered   bool            `json:"answered"`
	Answer     string          `json:"answer,omitempty"`
	By         string          `json:"by,omitempty"`
	Superseded bool            `json:"superseded"`
	Branch     string          `json:"branch,omitempty"`
	Change     string          `json:"change,omitempty"`
	RepoSpec   *jsonSpecChange `json:"repo_spec,omitempty"`
	TaskSpec   *jsonSpecChange `json:"task_spec,omitempty"`
	Expires    *time.Time      `json:"expires,omitempty"`
	// Delivery is how the answer reached the agent: delivered or failed, with Undelivered saying why.
	Delivery    string `json:"delivery,omitempty"`
	Undelivered string `json:"undelivered,omitempty"`
}

type jsonSpecChange struct {
	File string `json:"file,omitempty"`
	Base int    `json:"base"`
	Text string `json:"text"`
}

func jsonAskOf(a domain.Ask) jsonAsk {
	out := jsonAsk{
		ID: a.ID, Key: a.Key, Kind: string(a.Kind), Text: a.Text, Options: a.Options,
		Created: a.Created, Answered: a.Answered, Answer: a.Answer, By: string(a.By), Superseded: a.Superseded,
		Branch: a.Branch, Change: a.Change, Delivery: string(a.Delivery), Undelivered: a.Undelivered,
	}
	if a.Spec != nil {
		change := &jsonSpecChange{File: a.Spec.File, Base: a.Spec.Base, Text: a.Spec.Text}
		switch a.Spec.Kind() {
		case domain.SavedTaskKind, domain.TaskSpecKind:
			out.TaskSpec = change
		case domain.RepoSpecKind:
			out.RepoSpec = change
		case domain.SettingsKind:
		}
	}
	if !a.Expires.IsZero() {
		out.Expires = &a.Expires
	}
	return out
}

// askRoutes serve the desk's ask route, which takes its task's token.
func (s *server) askRoutes(r chi.Router) {
	if s.deps.Asks != nil {
		r.Post("/internal/tasks/{id}/asks", s.deskAsk)
		r.Post("/internal/tasks/{id}/asks/supersede", s.supersedeAsks)
		r.Get("/internal/tasks/{id}/repo-spec", s.deskRepoSpec)
	}
}

// personAskRoutes serve a person's list of a task's asks and their answer.
func (s *server) personAskRoutes(r chi.Router) {
	if s.deps.Asks != nil {
		r.With(s.onTask(seeTask)).Get("/api/tasks/{id}/asks", s.listAsks)
		r.With(s.onTask(changeTask)).Post("/api/tasks/{id}/asks/{ask}/answer", s.answerAsk)
		r.With(s.onTask(changeTask)).Post("/api/tasks/{id}/asks/{ask}/deliver", s.redeliverAsk)
	}
}

// proposalNeedsFiles is why files are not a proposal of the home.
const proposalNeedsFiles = "a proposal needs files, each a clean path from the root of the home"

// cleanProposal says whether files are a proposal of the home: some, each a clean path from its root.
func cleanProposal(files []domain.ProposedFile) bool {
	return len(files) > 0 && !slices.ContainsFunc(files, func(f domain.ProposedFile) bool { return !cleanHomePath(f.Path) })
}

// maxProposal bounds the body of a proposal, whose files are skills and specs.
const maxProposal = 1 << 20

// tooBig is the refusal of a proposal that holds more than maxProposal.
const tooBig = "a proposal holds at most 1 MiB, and this one holds more\n"

// deskAsk stores the agent's ask, or finds it again, and returns it with its answer once there is one. An answer in
// the body is a line typed into the terminal while the ask was open.
func (s *server) deskAsk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key     string                `json:"key"`
		Kind    domain.AskKind        `json:"kind"`
		Text    string                `json:"text"`
		Options []string              `json:"options"`
		Answer  string                `json:"answer"`
		Files   []domain.ProposedFile `json:"files"`
		// RepoSpec is the whole proposed repository spec, which makes the proposal one of the spec, not of the home.
		RepoSpec *string `json:"repo_spec"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProposal)).Decode(&in); err != nil || in.Key == "" || strings.TrimSpace(in.Text) == "" {
		http.Error(w, "an ask needs a key and its question", http.StatusBadRequest)
		return
	}
	if in.Kind == domain.AskPropose && in.RepoSpec != nil {
		got, err := s.deps.Asks.Propose(r.Context(), taskID(r), bearer(r), domain.Ask{Key: in.Key, Kind: in.Kind, Text: in.Text, Spec: &domain.SpecChange{Text: *in.RepoSpec}}, nil)
		s.writeAsk(w, r, got, err)
		return
	}
	if in.Kind == domain.AskPropose {
		s.deskPropose(w, r, domain.Ask{Key: in.Key, Kind: in.Kind, Text: in.Text}, in.Files)
		return
	}
	got, err := s.deps.Asks.Ask(r.Context(), taskID(r), bearer(r), domain.Ask{Key: in.Key, Kind: domain.AskQuestion, Text: in.Text, Options: in.Options})
	if err == nil && !got.Answered && strings.TrimSpace(in.Answer) != "" {
		got, err = s.deps.Asks.Answer(r.Context(), taskID(r), got.ID, in.Answer, domain.TerminalPerson, domain.SightOf(domain.Reach{}, "", time.Now()))
	}
	if err == nil {
		w.Header().Set("Cache-Control", "no-store")
	}
	s.writeAsk(w, r, got, err)
}

func (s *server) deskPropose(w http.ResponseWriter, r *http.Request, in domain.Ask, files []domain.ProposedFile) {
	if !cleanProposal(files) {
		http.Error(w, proposalNeedsFiles, http.StatusBadRequest)
		return
	}
	got, err := s.deps.Asks.Propose(r.Context(), taskID(r), bearer(r), in, files)
	s.writeAsk(w, r, got, err)
}

// deskRepoSpec gives the agent the newest spec of its task's repository, with its version, to propose a change over.
func (s *server) deskRepoSpec(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.Asks.RepoSpec(r.Context(), taskID(r), bearer(r))
	if err != nil {
		s.writeAsk(w, r, domain.Ask{}, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"version": v.N, "text": v.Text})
}

func (s *server) supersedeAsks(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Asks.Supersede(r.Context(), taskID(r), bearer(r))
	if err == nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	s.writeAsk(w, r, domain.Ask{}, err)
}

func (s *server) listAsks(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Asks.List(r.Context(), taskID(r))
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonAsk, len(list))
	for i, a := range list {
		out[i] = jsonAskOf(a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"asks": out})
}

func (s *server) answerAsk(w http.ResponseWriter, r *http.Request) {
	ask, err := strconv.ParseInt(chi.URLParam(r, "ask"), 10, 64)
	var in struct {
		Answer string `json:"answer"`
	}
	if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil || strings.TrimSpace(in.Answer) == "" {
		http.Error(w, "an answer needs the ask's number and the answer", http.StatusBadRequest)
		return
	}
	got, err := s.answer(r.Context(), taskID(r), ask, in.Answer, personOf(r.Context()), sightOf(r.Context()))
	var stale *domain.StaleSettingsError
	if errors.As(err, &stale) && got.Spec != nil {
		s.staleProposal(w, r, got, err)
		return
	}
	s.writeAsk(w, r, got, err)
}

// answer answers ask of the task as by, whose sight bounds what an Apply grants, and types the answer into the agent's
// terminal when the ask takes it so. It is the run page's answer route, which the person tools answer through too.
func (s *server) answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	got, err := s.deps.Asks.Answer(ctx, id, ask, answer, by, sight)
	if err == nil && got.Delivery == domain.AnswerDue {
		got, err = s.typeAnswered(ctx, got, by)
	}
	return got, err
}

// typeAnswered types a's answer as by after the answers given before it that are still due, and reads a back.
func (s *server) typeAnswered(ctx context.Context, a domain.Ask, by domain.Person) (domain.Ask, error) {
	if err := s.typeDue(ctx, a.Task, by); err != nil {
		return a, err
	}
	list, err := s.deps.Asks.List(ctx, a.Task)
	if err != nil {
		return a, fmt.Errorf("asks of %s: %w", a.Task, err)
	}
	if i := slices.IndexFunc(list, func(x domain.Ask) bool { return x.ID == a.ID }); i >= 0 {
		return list[i], nil
	}
	return a, domain.ErrNotFound
}

// staleProposal answers an Apply on a document that moved on past the proposal's base: 409 with the error and, as
// staleLine words it, the sentence a page prints. A task spec's answer adds the newest version and its text, as the
// editor answers a stale save.
func (s *server) staleProposal(w http.ResponseWriter, r *http.Request, a domain.Ask, err error) {
	body := map[string]any{"error": err.Error(), "stale": staleLine(a)}
	if a.Spec.Kind().OfTaskSpec() && s.deps.TaskSpecs != nil {
		cur, curErr := s.deps.TaskSpecs.Current(r.Context(), a.Spec.File)
		if curErr != nil {
			serverError(w, r, curErr)
			return
		}
		body["newest"], body["version"], body["text"] = cur.N, cur.N, cur.Text
	}
	writeJSON(w, http.StatusConflict, body)
}

func (s *server) writeAsk(w http.ResponseWriter, r *http.Request, a domain.Ask, err error) {
	switch {
	case errors.Is(err, domain.ErrBadToken):
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "no such ask", http.StatusNotFound)
	case errors.Is(err, domain.ErrRefused):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, jsonAskOf(a))
	}
}
