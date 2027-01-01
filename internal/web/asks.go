package web

import (
	"context"
	"encoding/json"
	"errors"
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
	// Propose opens the change of the files on a branch of the home and keeps it as the ask in, which never waits.
	// With in.Spec set it keeps a change of the repository spec instead.
	Propose(ctx context.Context, id domain.TaskID, token string, in domain.Ask, files []domain.ProposedFile) (domain.Ask, error)
	// RepoSpec is the newest spec of the task's repository, which its agent proposes a change over with Propose and
	// a domain.SpecChange.
	RepoSpec(ctx context.Context, id domain.TaskID, token string) (domain.SettingsVersion, error)
	// Claim takes an answer due or failed for typing, so one caller types it, and refuses one taken already.
	Claim(ctx context.Context, id domain.TaskID, ask int64) (domain.Ask, error)
	// TaskSpec is the newest version of the task's spec, the saved spec it started from or its own, which its agent
	// proposes a change over with ProposeTaskSpec, whose in.Spec holds the whole new text.
	TaskSpec(ctx context.Context, id domain.TaskID, token string) (domain.StoredSpec, error)
	// A change of the task's own spec that gives no more access applies before nobody is asked; for any other change
	// nobody says whether no person who decides would be told of it, and the answer is domain.ErrNobodyDecides then.
	ProposeTaskSpec(ctx context.Context, id domain.TaskID, token string, in domain.Ask, nobody func() (bool, error)) (domain.Ask, error)
	// ProposeSettings keeps the task's agent's change of the organisation settings, which in.Spec holds whole or as
	// edits, as an ask over the newest version. A task a Try measures keeps it apart, over the version the task started under.
	ProposeSettings(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.Ask, error)
	// ProposeBox changes the lines of the Box the task works in to in.Spec, whole or as edits: at once when they give no
	// more access, else as an ask the Box's maker decides. With no in.Spec it reads them.
	ProposeBox(ctx context.Context, id domain.TaskID, token string, in domain.Ask) (domain.BoxProposal, error)
	// ProposeLink keeps the link of the repository name names to the channel of the task's thread as the ask in.
	ProposeLink(ctx context.Context, id domain.TaskID, token string, in domain.Ask, name string) (domain.Ask, error)
	// ProposeHeld keeps the edits in.SpecEdits of the settings of the repository name names, which the task's thread holds
	// through its link, as the ask in.
	ProposeHeld(ctx context.Context, id domain.TaskID, token string, in domain.Ask, name string) (domain.Ask, error)
	// ReadHeld is the settings of the repository name names, which the task's thread holds through its link.
	ReadHeld(ctx context.Context, id domain.TaskID, token, name string) (string, error)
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
		case domain.SettingsKind, domain.BoxKind:
		}
	}
	if !a.Expires.IsZero() {
		out.Expires = &a.Expires
	}
	return out
}

// askRoutes serve the desk's route that takes its task's token: reading the repository spec.
func (s *server) askRoutes(r chi.Router) {
	if s.deps.Asks != nil {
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
	if err != nil || got.Delivery != domain.AnswerDue {
		return got, err //nolint:wrapcheck // writeAsk and the person tools word it
	}
	return s.talk.DeliverInTurn(ctx, got, by) //nolint:wrapcheck // the service names the ask and the task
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
