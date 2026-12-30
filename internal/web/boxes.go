package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// BoxLister reads the tasks whose Boxes the Boxes list may show, as the sight sees them, newest first.
type BoxLister interface {
	BoxTasks(ctx context.Context, sight domain.Sight, now time.Time) ([]domain.BoxedTask, error)
}

// boxListRoutes serve the Boxes page and its list in JSON. Left without a BoxLister the portal serves neither.
func (s *server) boxListRoutes(r chi.Router) {
	if s.deps.BoxList == nil {
		return
	}
	r.Get("/boxes", s.boxesPage)
	r.Get("/api/boxes", s.listBoxesSeen)
}

// boxRowView is a Box as one row of the Boxes page and one entry of its list in JSON tell it. Name is what a person types
// before .moor to ssh into it.
type boxRowView struct {
	Name, Task, Title string
	Box               domain.BoxName
	Key               domain.Person
	By, ByFull, Login string
	Host              string
	State, Kind       string
	// Note says what an asleep Box waits for, in the words of the Box tab without its first sentence.
	Note string
}

// boxGlyphKinds is the glyph before the state word, as stateGlyph draws it.
var boxGlyphKinds = map[domain.BoxState]string{
	domain.BoxStarting: "setup", domain.BoxReady: "working", domain.BoxStopped: "closed", domain.BoxAsleep: "asleep", domain.BoxFailed: "failed",
}

// Runs tells whether a person may open the Box from here, which only a running one offers.
func (v boxRowView) Runs() bool { return v.State == boxShellStates[domain.BoxReady].word }

func (v boxRowView) SSH() string { return v.Name + ".moor" }

func (s *server) boxRows(ctx context.Context) ([]boxRowView, error) {
	tasks, err := s.deps.BoxList.BoxTasks(ctx, sightOf(ctx), s.now())
	if err != nil {
		return nil, fmt.Errorf("list Boxes: %w", err)
	}
	listed := domain.ListedBoxes(tasks)
	starters := make([]domain.Person, len(listed))
	for i, b := range listed {
		starters[i] = b.Task.StartedBy
	}
	names, hosts := s.namesOf(ctx, starters...), s.hostNames(ctx)
	out := make([]boxRowView, len(listed))
	for i, b := range listed {
		t, state := b.Task, b.Box.State
		out[i] = boxRowView{
			Name: b.SSH(), Box: b.Box.Name, Task: string(t.ID), Title: taskTitle(t), Key: t.StartedBy,
			By: names.label(t.StartedBy), ByFull: names.of(t.StartedBy), Login: names.login(t.StartedBy),
			Host: cmp.Or(hosts[t.Runner], string(t.Runner)), State: boxShellStates[state].word, Kind: boxGlyphKinds[state],
		}
		if state == domain.BoxAsleep {
			out[i].Note = boxWakes + "."
		}
	}
	return out, nil
}

// hostNames names each machine by its id, a machine that has no name by the id itself. One read serves the whole list.
func (s *server) hostNames(ctx context.Context) map[domain.RunnerID]string {
	out := map[domain.RunnerID]string{}
	if s.deps.Machines == nil {
		return out
	}
	ms, err := s.deps.Machines.Machines(ctx)
	if err != nil {
		return out
	}
	for _, m := range ms {
		out[m.ID] = displayName(m)
	}
	return out
}

func (s *server) boxesPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.boxRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, boxesScreen(s.settingsPageData(r), rows, s.installLine()))
}

type jsonBox struct {
	Name           string `json:"name"`
	Task           int    `json:"task"`
	Title          string `json:"title"`
	StartedBy      string `json:"started_by"`
	StartedByLogin string `json:"started_by_login,omitempty"`
	State          string `json:"state"`
	Host           string `json:"host"`
	SSH            string `json:"ssh"`
}

// listBoxesSeen answers with the Boxes the person may see, each with its task, its host and the name to ssh into it.
func (s *server) listBoxesSeen(w http.ResponseWriter, r *http.Request) {
	rows, err := s.boxRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonBox, len(rows))
	for i, v := range rows {
		task, _ := strconv.Atoi(v.Task)
		out[i] = jsonBox{Name: v.Name, Task: task, Title: v.Title, StartedBy: string(v.Key), StartedByLogin: v.Login, State: v.State, Host: v.Host, SSH: v.SSH()}
	}
	writeJSON(w, http.StatusOK, map[string]any{"boxes": out})
}
