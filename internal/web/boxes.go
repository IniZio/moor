package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// BoxLister reads the tasks whose Boxes the Boxes list may show, as the sight sees them, newest first.
type BoxLister interface {
	BoxTasks(ctx context.Context, sight domain.Sight, now time.Time) ([]domain.BoxedTask, error)
}

// HeldBoxKeeper makes, deletes and lists the Boxes people hold. A name is empty for moor to pick one, and ref is a Box's
// id or a name by holds.
type HeldBoxKeeper interface {
	MakeBox(ctx context.Context, owner domain.Person, name string) (domain.Box, error)
	DeleteBox(ctx context.Context, by domain.Person, ref string) error
	AllBoxes(ctx context.Context) ([]domain.Box, error)
}

// boxListRoutes serve the Boxes page and its list in JSON. Left without a BoxLister the portal serves neither.
func (s *server) boxListRoutes(r chi.Router) {
	if s.deps.BoxList == nil {
		return
	}
	r.Get("/boxes", s.boxesPage)
	r.Get("/api/boxes", s.listBoxesSeen)
	if s.deps.HeldBoxes != nil {
		r.Post("/api/boxes", s.makeBox)
		r.Delete("/api/boxes/{ref}", s.deleteBox)
	}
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
	// Note says what an asleep Box waits for, in the words of the Box tab without its first sentence, and why a failed
	// held Box failed.
	Note string
	// ID is a held Box's, zero for a task's, and Mine says the reader made it.
	ID   int64
	Mine bool
}

// boxGlyphKinds is the glyph before the state word, as stateGlyph draws it.
var boxGlyphKinds = map[domain.BoxState]string{
	domain.BoxStarting: "setup", domain.BoxReady: "working", domain.BoxStopped: "closed", domain.BoxAsleep: "asleep", domain.BoxFailed: "failed",
}

// Runs tells whether a person may open the Box from here, which only a running one offers.
func (v boxRowView) Runs() bool { return v.State == boxShellStates[domain.BoxReady].word }

// Enters tells whether a person may get into the Box from here, which goes through the task that works in it.
func (v boxRowView) Enters() bool { return v.Runs() && v.Task != "" }

// SSH is the name to ssh into the Box: a task's, or a running held Box's for its owner alone.
func (v boxRowView) SSH() string {
	if v.Task == "" && (!v.Mine || !v.Runs()) {
		return ""
	}
	return v.Name + ".moor"
}

func (s *server) boxRows(ctx context.Context) ([]boxRowView, error) {
	tasks, err := s.deps.BoxList.BoxTasks(ctx, sightOf(ctx), s.now())
	if err != nil {
		return nil, fmt.Errorf("list Boxes: %w", err)
	}
	listed := domain.ListedBoxes(tasks)
	held, err := s.heldBoxes(ctx)
	if err != nil {
		return nil, err
	}
	people := make([]domain.Person, 0, len(listed)+len(held))
	for _, b := range listed {
		people = append(people, b.Task.StartedBy)
	}
	for _, b := range held {
		people = append(people, b.Owner)
	}
	names, hosts := s.namesOf(ctx, people...), s.hostNames(ctx)
	out := make([]boxRowView, len(listed), len(listed)+len(held))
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
	for _, b := range held {
		out = append(out, heldRow(b, names, hosts, personOf(ctx)))
	}
	return out, nil
}

// heldStates are the held Box states as the Box states whose words and glyphs the list shows.
var heldStates = map[domain.HeldBoxState]domain.BoxState{
	domain.HeldBoxCreating: domain.BoxStarting, domain.HeldBoxRunning: domain.BoxReady, domain.HeldBoxAsleep: domain.BoxAsleep,
	domain.HeldBoxStopped: domain.BoxStopped, domain.HeldBoxFailed: domain.BoxFailed,
}

func heldRow(b domain.Box, names personNames, hosts map[domain.RunnerID]string, me domain.Person) boxRowView {
	state := heldStates[b.State]
	return boxRowView{
		Name: string(b.Name), Box: b.Name, Key: b.Owner, By: names.label(b.Owner), ByFull: names.of(b.Owner), Login: names.login(b.Owner),
		Host: cmp.Or(hosts[b.Host], string(b.Host)), State: boxShellStates[state].word, Kind: boxGlyphKinds[state], Note: b.Reason,
		ID: b.ID, Mine: b.Owner == me,
	}
}

// heldBoxes are the held Boxes the list shows the reader, as domain.Box.Listed decides.
func (s *server) heldBoxes(ctx context.Context) ([]domain.Box, error) {
	if s.deps.HeldBoxes == nil {
		return nil, nil
	}
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list held Boxes: %w", err)
	}
	return slices.DeleteFunc(all, func(b domain.Box) bool { return !b.Listed(personOf(ctx)) }), nil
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
	render(w, r, http.StatusOK, boxesScreen(s.settingsPageData(r), rows, s.installLine(), s.deps.HeldBoxes != nil))
}

type jsonBox struct {
	ID             int64  `json:"id,omitempty"`
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Task           int    `json:"task,omitempty"`
	Title          string `json:"title"`
	StartedBy      string `json:"started_by"`
	StartedByLogin string `json:"started_by_login,omitempty"`
	State          string `json:"state"`
	Host           string `json:"host"`
	SSH            string `json:"ssh,omitempty"`
}

func jsonOf(v boxRowView) jsonBox {
	task, _ := strconv.Atoi(v.Task)
	return jsonBox{ID: v.ID, Name: v.Name, Owner: string(v.Key), Task: task, Title: v.Title, StartedBy: string(v.Key), StartedByLogin: v.Login, State: v.State, Host: v.Host, SSH: v.SSH()}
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
		out[i] = jsonOf(v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"boxes": out})
}

// msgBoxName is the refusal of a name the Box name rule does not take.
const msgBoxName = "A Box name is a lower-case letter, then up to 19 of a-z, 0-9 and -."

// makeBox makes the signed-in person's held Box and answers it as the list shows it; the page's form reloads the page.
func (s *server) makeBox(w http.ResponseWriter, r *http.Request) {
	name, err := askedBoxName(w, r)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, "Send a Box name as {\"name\": \"api\"}, or none for moor to pick one.")
		return
	}
	ctx := r.Context()
	b, err := s.deps.HeldBoxes.MakeBox(ctx, personOf(ctx), name)
	var refusal domain.BoxRefusal
	switch {
	case errors.Is(err, domain.ErrExists):
		refuse(w, r, http.StatusConflict, "You already have a Box named "+name+".")
	case errors.As(err, &refusal):
		refuse(w, r, http.StatusConflict, string(refusal))
	case errors.Is(err, domain.ErrTaskSSHName):
		refuse(w, r, http.StatusBadRequest, domain.ErrTaskSSHName.Error())
	case errors.Is(err, domain.ErrBadBoxName):
		refuse(w, r, http.StatusBadRequest, msgBoxName)
	case err != nil:
		serverError(w, r, err)
	case isHTMX(r):
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusCreated)
	default:
		writeJSON(w, http.StatusCreated, jsonOf(heldRow(b, s.namesOf(ctx, b.Owner), s.hostNames(ctx), b.Owner)))
	}
}

// askedBoxName reads the name a make asks for: a form field from the page, or JSON with nothing but an optional name.
func askedBoxName(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if isHTMX(r) {
		if err := r.ParseForm(); err != nil {
			return "", fmt.Errorf("read the Box form: %w", err)
		}
		return strings.TrimSpace(r.PostForm.Get("name")), nil
	}
	var in struct {
		Name string `json:"name"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the Box ask: %w", err)
	}
	return strings.TrimSpace(in.Name), nil
}

// deleteBox deletes a held Box by its id or by a name the signed-in person holds; only its owner may.
func (s *server) deleteBox(w http.ResponseWriter, r *http.Request) {
	err := s.deps.HeldBoxes.DeleteBox(r.Context(), personOf(r.Context()), chi.URLParam(r, "ref"))
	switch {
	case errors.Is(err, domain.ErrNotBoxOwner):
		refuse(w, r, http.StatusForbidden, domain.ErrNotBoxOwner.Error())
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	case isHTMX(r):
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
