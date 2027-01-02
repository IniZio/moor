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
// A Box made by MakeBox sleeps after moor's default and has no repository. WakeBox wakes an asleep Box of key for its owner's ssh, and
// BoxUsed notes a person's exec in it, or an ssh connection or shell open into it.
type HeldBoxKeeper interface {
	MakeBox(ctx context.Context, owner domain.Person, name string) (domain.Box, error)
	MakeBoxFor(ctx context.Context, owner domain.Person, name string, sleepAfter time.Duration, repo domain.Repo, host domain.RunnerID) (domain.Box, error)
	DeleteBox(ctx context.Context, by domain.Person, ref string) error
	SleepHeldBox(ctx context.Context, by domain.Person, ref string) error
	StartHeldBox(ctx context.Context, by domain.Person, ref string) error
	WakeBox(ctx context.Context, key domain.TaskID) error
	BoxUsed(ctx context.Context, key domain.TaskID)
	AllBoxes(ctx context.Context) ([]domain.Box, error)
}

// boxListRoutes serve the Boxes page and its list in JSON. Left without a BoxLister the portal serves neither.
func (s *server) boxListRoutes(r chi.Router) {
	if s.deps.BoxList == nil {
		return
	}
	r.Get("/boxes", s.boxesPage)
	r.Get("/api/boxes", s.listBoxesSeen)
	r.Get("/api/boxes/events", s.boxEvents)
	if s.deps.HeldBoxes != nil {
		r.Post("/api/boxes", s.makeBox)
		r.Delete("/api/boxes/{ref}", s.deleteBox)
		r.Post("/api/boxes/{ref}/sleep", s.actOnBox(s.deps.HeldBoxes.SleepHeldBox))
		r.Post("/api/boxes/{ref}/start", s.actOnBox(s.deps.HeldBoxes.StartHeldBox))
	}
	s.boxPageRoutes(r)
	if s.deps.BoxSpecs != nil {
		r.Get("/api/boxes/{ref}/spec", s.boxSpec)
		r.Put("/api/boxes/{ref}/spec", s.saveBoxSpec)
		r.Get("/api/boxes/{ref}/blocked", s.boxBlocked)
		r.Post("/api/boxes/{ref}/blocked/{bid}", s.allowOnBox)
		r.Post("/boxes/{ref}/blocked/{bid}", s.boxRefusedDecide)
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
	// Using says who uses a running held Box now, empty for nobody.
	Using string
	// ID is a held Box's, zero for a task's, and Mine says the reader made it.
	ID   int64
	Mine bool
	// SleepAfter is a held Box's, as a person types it, and Repo the owner/name of the repository it was made for.
	SleepAfter, Repo string
	// Slept says its owner put the asleep Box to sleep, so ssh into it is refused and only Start wakes it.
	Slept bool
	// box is the state of a task's Box, as its rows tell it.
	box domain.BoxState
}

// boxGlyphKinds is the glyph before the state word, as stateGlyph draws it.
var boxGlyphKinds = map[domain.BoxState]string{
	domain.BoxStarting: "setup", domain.BoxReady: "working", domain.BoxStopped: "closed", domain.BoxAsleep: "asleep", domain.BoxFailed: "failed",
	domain.BoxQueued: "queued",
}

// Runs tells whether a person may open the Box from here, which only a running one offers.
func (v boxRowView) Runs() bool { return v.State == boxShellStates[domain.BoxReady].word }

// Enters tells whether a person may get into the Box from here, which goes through the task that works in it.
func (v boxRowView) Enters() bool { return v.Runs() && v.Task != "" }

// Wakes tells whether the reader may wake the Box from here: their own held Box, asleep.
func (v boxRowView) Wakes() bool {
	return v.ID != 0 && v.Mine && v.State == boxShellStates[domain.BoxAsleep].word
}

// Sleeps tells whether the reader may put the Box to sleep from here: their own held Box, running.
func (v boxRowView) Sleeps() bool { return v.ID != 0 && v.Mine && v.Runs() }

// SSH is the name to ssh into the Box: a task's, or a held Box's for its owner alone while it runs or sleeps, as ssh
// wakes it.
func (v boxRowView) SSH() string {
	if v.Task == "" && !v.Sleeps() && !v.Wakes() {
		return ""
	}
	return v.Name + ".moor"
}

func (s *server) boxRows(ctx context.Context) ([]boxRowView, error) {
	tasks, err := s.deps.BoxList.BoxTasks(ctx, sightOf(ctx), s.now())
	if err != nil {
		return nil, fmt.Errorf("list Boxes: %w", err)
	}
	return s.rowsOf(ctx, tasks)
}

// rowsOf is the Boxes list of the tasks the sight sees, then every held Box.
func (s *server) rowsOf(ctx context.Context, tasks []domain.BoxedTask) ([]boxRowView, error) {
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
			Host: cmp.Or(hosts[t.Runner], string(t.Runner)), State: boxShellStates[state].word, Kind: boxGlyphKinds[state], box: state,
		}
		if state == domain.BoxAsleep {
			out[i].Note = boxWakes + "."
		}
	}
	used := s.boxesUsed(ctx)
	for _, b := range held {
		v := heldRow(b, names, hosts, personOf(ctx))
		if v.Runs() {
			v.Using = used[b.Key]
		}
		out = append(out, v)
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
	v := boxRowView{
		Name: string(b.Name), Box: b.Name, Key: b.Owner, By: names.label(b.Owner), ByFull: names.of(b.Owner), Login: names.login(b.Owner),
		Host: cmp.Or(hosts[b.Host], string(b.Host)), State: boxShellStates[state].word, Kind: boxGlyphKinds[state], Note: b.Reason,
		ID: b.ID, Mine: b.Owner == me, Slept: !b.ReachWakes(), SleepAfter: domain.SleepAfterWords(b.SleepAfter),
	}
	if b.Repo != (domain.Repo{}) {
		v.Repo = string(b.Repo.Path)
	}
	switch {
	case v.Wakes() && !b.ReachWakes():
		v.Note = "Start wakes it."
	case v.Wakes() && b.Reason != "":
		v.Note = "Could not wake: " + strings.TrimSuffix(b.Reason, ".") + ". ssh " + v.SSH() + " or Start tries again."
	case v.Wakes():
		v.Note = "ssh " + v.SSH() + " or Start wakes it."
	}
	return v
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
	menu := s.repoMenuOf(r.Context())
	menu.Hosts = s.hostChoices(r.Context())
	render(w, r, http.StatusOK, boxesScreen(s.pageData(r), rows, stampOf(rows), s.installLine(), s.deps.HeldBoxes != nil, menu))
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
	SleepAfter     string `json:"sleep_after,omitempty"`
	Repository     string `json:"repository,omitempty"`
	Note           string `json:"note,omitempty"`
}

func jsonOf(v boxRowView) jsonBox {
	task, _ := strconv.Atoi(v.Task)
	return jsonBox{ID: v.ID, Name: v.Name, Owner: string(v.Key), Task: task, Title: v.Title, StartedBy: string(v.Key), StartedByLogin: v.Login, State: v.State, Host: v.Host, SSH: v.SSH(), SleepAfter: v.SleepAfter, Repository: v.Repo, Note: v.Note}
}

// boxesSeen is the list GET /api/boxes and the box_list tool both answer with: the Boxes the person may see, each with its
// task, its host and the name to ssh into it.
func (s *server) boxesSeen(ctx context.Context) (map[string]any, error) {
	rows, err := s.boxRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]jsonBox, len(rows))
	for i, v := range rows {
		out[i] = jsonOf(v)
	}
	return map[string]any{"boxes": out}, nil
}

// listBoxesSeen answers with the Boxes the person may see, each with its task, its host and the name to ssh into it.
// The Boxes page asks for the same list as rows, which is why the answer varies on HX-Request.
func (s *server) listBoxesSeen(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) {
		rows, err := s.boxRows(r.Context())
		if err != nil {
			serverError(w, r, err)
			return
		}
		render(w, r, http.StatusOK, boxesRefreshed(rows))
		return
	}
	list, err := s.boxesSeen(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// boxEvents serves GET /api/boxes/events. The stamp is taken over the rows the reader sees, read at s.now(), so a Box
// that starts, becomes ready or falls asleep changes it, and since is the stamp the page was drawn with.
func (s *server) boxEvents(w http.ResponseWriter, r *http.Request) {
	sess, err := openStream(w, r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	stamp := func(ctx context.Context) (string, error) {
		rows, err := s.boxRows(ctx)
		return stampOf(rows), err
	}
	s.newFeed(sess, "boxes", r.URL.Query().Get("since"), 0, stamp).run(r.Context(), "box events")
}

// msgBoxName is the refusal of a name the Box name rule does not take.
const msgBoxName = "A Box name is a lower-case letter, then up to 19 of a-z, 0-9 and -."

// makeBox makes the signed-in person's held Box and answers it as the list shows it; the page's form reloads the page.
func (s *server) makeBox(w http.ResponseWriter, r *http.Request) {
	ask, err := askedBox(w, r)
	if err != nil && !errors.Is(err, domain.ErrSleepAfter) {
		refuse(w, r, http.StatusBadRequest, "Send a Box name as {\"name\": \"api\"}, or none for moor to pick one, and a repository as {\"repository\": \"example-org/shop-web\"} to check it out in the Box. A host goes in as {\"host\": \"build-1\"}.")
		return
	}
	ctx := r.Context()
	liftDeadlines(w)
	var b domain.Box
	if err == nil {
		b, err = s.makeHeld(ctx, ask)
	}
	if code, why := boxRefusal(err, ask.name); code != 0 {
		refuse(w, r, code, why)
		return
	}
	switch {
	case err != nil:
		serverError(w, r, err)
	case isHTMX(r):
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusCreated)
	default:
		writeJSON(w, http.StatusCreated, s.madeRow(ctx, b))
	}
}

type newBoxAsk struct {
	name       string
	sleepAfter *time.Duration
	repo, host string
}

// makeHeld makes the signed-in person's held Box, sleeping after moor's default when sleepAfter is nil, for the repository
// repo names, none when it is empty. Whoever may start a task on that repository may make it, as startRepo says, and
// anyone else's make is a *startRefusal. A make refused while its host restarts is tried again until the host is back.
func (s *server) makeHeld(ctx context.Context, ask newBoxAsk) (domain.Box, error) {
	if ask == (newBoxAsk{name: ask.name}) {
		return s.onceHostBack(ctx, func() (domain.Box, error) { return s.deps.HeldBoxes.MakeBox(ctx, personOf(ctx), ask.name) })
	}
	sleepAfter := domain.DefaultSleepAfter
	if ask.sleepAfter != nil {
		sleepAfter = *ask.sleepAfter
	}
	var made domain.Repo
	if ask.repo != "" {
		r, why, status := s.startRepo(ctx, ask.repo)
		if why != "" {
			return domain.Box{}, &startRefusal{status, why}
		}
		made = r
	}
	host, err := s.askedHost(ctx, ask.host)
	if err != nil {
		return domain.Box{}, err
	}
	return s.onceHostBack(ctx, func() (domain.Box, error) {
		return s.deps.HeldBoxes.MakeBoxFor(ctx, personOf(ctx), ask.name, sleepAfter, made, host)
	})
}

// onceHostBack makes a Box with create, which makes none when it fails.
func (s *server) onceHostBack(ctx context.Context, create func() (domain.Box, error)) (b domain.Box, err error) {
	err = s.whileRelinking(ctx, func(err error) bool { return errors.Is(err, domain.ErrLinkMoving) }, func() error {
		b, err = create()
		return err
	})
	return b, err
}

// madeRow is the Box b the signed-in person made, as the list shows it.
func (s *server) madeRow(ctx context.Context, b domain.Box) jsonBox {
	return jsonOf(heldRow(b, s.namesOf(ctx, b.Owner), s.hostNames(ctx), b.Owner))
}

// boxRefusal is the status and the one sentence both doors to the held Boxes answer a refused make, sleep, start or
// delete of name with, and zero for an error that is no refusal.
func boxRefusal(err error, name string) (int, string) {
	var refusal domain.BoxRefusal
	var start *startRefusal
	switch {
	case errors.As(err, &start):
		return start.status, start.why
	case errors.Is(err, domain.ErrNotBoxOwner):
		return http.StatusForbidden, domain.ErrNotBoxOwner.Error()
	case errors.As(err, &refusal):
		return http.StatusConflict, string(refusal)
	case errors.Is(err, domain.ErrExists):
		return http.StatusConflict, "You already have a Box named " + name + "."
	case errors.Is(err, domain.ErrTaskSSHName):
		return http.StatusBadRequest, domain.ErrTaskSSHName.Error()
	case errors.Is(err, domain.ErrBadBoxName):
		return http.StatusBadRequest, msgBoxName
	case errors.Is(err, domain.ErrSleepAfter):
		return http.StatusBadRequest, err.Error()
	}
	return 0, ""
}

// askedBox reads what a make asks for: form fields from the page, or JSON with nothing but an optional name,
// sleep_after, a duration or 0, repository and host.
func askedBox(w http.ResponseWriter, r *http.Request) (newBoxAsk, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if isHTMX(r) {
		if err := r.ParseForm(); err != nil {
			return newBoxAsk{}, fmt.Errorf("read the Box form: %w", err)
		}
		field := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
		return newBoxAsk{name: field("name"), repo: field("repository"), host: field("host")}, nil
	}
	var in struct {
		Name       string          `json:"name"`
		SleepAfter json.RawMessage `json:"sleep_after"`
		Repository string          `json:"repository"`
		Host       string          `json:"host"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		return newBoxAsk{}, fmt.Errorf("read the Box ask: %w", err)
	}
	ask := newBoxAsk{name: strings.TrimSpace(in.Name), repo: strings.TrimSpace(in.Repository), host: strings.TrimSpace(in.Host)}
	if in.SleepAfter == nil {
		return ask, nil
	}
	var typed string
	if json.Unmarshal(in.SleepAfter, &typed) != nil {
		typed = string(in.SleepAfter)
	}
	after, err := domain.ParseSleepAfter(typed)
	ask.sleepAfter = &after
	return ask, err //nolint:wrapcheck // its error is the sentence a person reads
}

// actOnBox serves a sleep or a start of a held Box by its id or a name the signed-in person holds; only its owner may,
// and one already where it is asked to be is left there.
func (s *server) actOnBox(act func(context.Context, domain.Person, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ref := chi.URLParam(r, "ref")
		err := act(r.Context(), personOf(r.Context()), ref)
		code, why := boxRefusal(err, ref)
		switch {
		case code != 0:
			refuse(w, r, code, why)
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
}

// deleteBox deletes a held Box by its id or by a name the signed-in person holds; only its owner may. The page goes to
// the Boxes list, as the Box's own page is gone with it.
func (s *server) deleteBox(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	err := s.deps.HeldBoxes.DeleteBox(r.Context(), personOf(r.Context()), ref)
	code, why := boxRefusal(err, ref)
	switch {
	case code != 0:
		refuse(w, r, code, why)
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	case isHTMX(r):
		w.Header().Set("HX-Redirect", "/boxes")
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
