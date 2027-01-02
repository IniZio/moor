package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// partShell is the Box page's Shell tab; its Screen tab is partScreen, which the page opens on.
const partShell = "shell"

// boxPageRoutes serve the page of every Box the Boxes list shows, and the screen and shell of a held Box by its own
// key, which a task's routes do not reach.
func (s *server) boxPageRoutes(r chi.Router) {
	r.Get("/boxes/{ref}", s.boxPage)
	r.Get("/boxes/{ref}/{part}", s.boxPage)
	if s.deps.HeldBoxes == nil {
		return
	}
	r.Get("/api/boxes/{ref}/events", s.boxPageEvents)
	if s.servesScreens() {
		r.Post("/api/boxes/{ref}/screen/address", s.heldScreenAddress)
		r.Post("/api/boxes/{ref}/screen/hand", s.heldScreenHand)
	}
	if s.deps.Shells != nil {
		r.Get("/api/boxes/{ref}/shell", s.heldShell)
	}
}

// boxPageView is the page of one Box: who is here now, its tasks, what it may reach, and its Screen and Shell tabs,
// Part being the one shown.
type boxPageView struct {
	Row   boxRowView
	Part  string
	Lead  string
	Here  []hereRow
	Tasks []boxTaskRow
	Reach []reachRow
	// Commands are the last commands that ended in a held Box, newest first.
	Commands []commandRow
	// Happened is the newest of each note of a held Box, newest first.
	Happened []happenedRow
	// Refused is what the Box's proxy refused that nobody decided, for its maker alone.
	Refused []boxRefusedRow
	// Screen and Shell are the two tabs; Screen's Steers says the reader may take the screen over.
	Screen, Shell boxWell
	// Stamp is of what the page's stream follows: who is here, what happened, the refused requests and the two tabs.
	Stamp string
}

// hereRow is one who is in the Box now: a task's agent, a person holding its screen, a person with ssh or a Shell tab
// open into it, or a command that runs in it.
type hereRow struct {
	Who, Through, State, Kind string
}

// boxTaskRow is a task that works, or worked, in the Box.
type boxTaskRow struct {
	Href, Title, State, Kind, By string
	// Result is the task's lead result and ResultHref where it opens, empty when it has none.
	Result, ResultHref string
}

// reachRow is one thing the Box may reach and where that comes from.
type reachRow struct {
	What, From string
}

// happenedRow is one thing that happened to the Box and when.
type happenedRow struct {
	What, When string
}

// boxWell is one tab of the Box's display: where it asks, the Box it names, whether it opens and, when not, why.
type boxWell struct {
	Address, Hand, Box string
	Opens, Steers      bool
	Why                string
	Seat               screenHand
}

// Ref is the Box as its page's address names it: a task's Box and the reader's own by name, anyone else's held Box by
// its id, as a name is one per maker.
func (v boxRowView) Ref() string {
	if v.ID != 0 && !v.Mine {
		return strconv.FormatInt(v.ID, 10)
	}
	return v.Name
}

// PageHref is the address of the Box's page, on part when it is not empty.
func (v boxRowView) PageHref(part string) string {
	if part == "" {
		return "/boxes/" + v.Ref()
	}
	return "/boxes/" + v.Ref() + "/" + part
}

func (s *server) boxPage(w http.ResponseWriter, r *http.Request) {
	part := cmp.Or(chi.URLParam(r, "part"), partScreen)
	if part != partScreen && part != partShell {
		s.notFound(w, r)
		return
	}
	v, err := s.boxPageOf(r.Context(), chi.URLParam(r, "ref"))
	if err != nil {
		s.boxPageError(w, r, err)
		return
	}
	v.Part = part
	render(w, r, http.StatusOK, boxPageScreen(s.pageData(r), v))
}

// boxPageEvents serves GET /api/boxes/{ref}/events: a box event each time who is in the Box, what it was refused or its
// tabs change, since
// being the stamp the page was drawn with. The seat lives only on the replica with the link, so no row tells of it.
func (s *server) boxPageEvents(w http.ResponseWriter, r *http.Request) {
	ref := chi.URLParam(r, "ref")
	if _, err := s.boxPageOf(r.Context(), ref); err != nil {
		s.boxPageError(w, r, err)
		return
	}
	sess, err := openStream(w, r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	stamp := func(ctx context.Context) (string, error) {
		v, err := s.boxPageOf(ctx, ref)
		return v.Stamp, err
	}
	s.newFeed(sess, "box", r.URL.Query().Get("since"), 0, stamp).run(r.Context(), "Box page events")
}

func (s *server) boxPageError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, domain.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	serverError(w, r, err)
}

// boxPageOf is the page of the Box ref names among those the reader's Boxes list shows.
func (s *server) boxPageOf(ctx context.Context, ref string) (boxPageView, error) {
	tasks, err := s.deps.BoxList.BoxTasks(ctx, sightOf(ctx), s.now())
	if err != nil {
		return boxPageView{}, fmt.Errorf("list Boxes: %w", err)
	}
	rows, err := s.rowsOf(ctx, tasks)
	if err != nil {
		return boxPageView{}, err
	}
	i := slices.IndexFunc(rows, func(v boxRowView) bool { return v.Ref() == ref })
	if i < 0 {
		return boxPageView{}, domain.ErrNotFound
	}
	v := boxPageView{Row: rows[i], Lead: boxLead(rows[i])}
	if v.Row.ID != 0 {
		s.heldPage(ctx, &v, tasks)
	} else {
		s.taskBoxPage(ctx, &v, tasks)
	}
	v.Refused = s.boxRefused(ctx, v)
	v.Stamp = stampOf([]any{v.Here, v.Commands, v.Happened, v.Refused, v.Screen, v.Shell})
	return v, nil
}

// boxLead is the line after the Box's state: whose it is, its host and repository, when it sleeps and how to ssh in.
func boxLead(v boxRowView) string {
	parts := []string{v.By + "'s"}
	if v.Mine {
		parts[0] = "yours"
	}
	parts = append(parts, v.Host)
	if v.Repo != "" {
		parts = append(parts, v.Repo)
	}
	if v.SleepAfter != "" && v.SleepAfter != "never" {
		parts = append(parts, "sleeps after "+v.SleepAfter+" without use")
	}
	if ssh := v.SSH(); ssh != "" {
		parts = append(parts, "ssh "+ssh)
	}
	return strings.Join(parts, " · ")
}

// heldPage fills v, a held Box's page: the task working in it and whoever holds its screen, the tasks in sight that
// worked in it, its repository, and its screen and shell by its own key, which its maker alone steers and enters.
func (s *server) heldPage(ctx context.Context, v *boxPageView, tasks []domain.BoxedTask) {
	key, id := domain.HeldBoxKey(v.Row.ID), strconv.FormatInt(v.Row.ID, 10)
	b, _ := s.heldBox(ctx, key)
	v.Happened = happenedRows(b.Notes)
	inBox := tasksIn(tasks, key)
	listed := s.listingsOf(ctx, inBox)
	for _, t := range inBox {
		v.Tasks = append(v.Tasks, s.taskRowOf(ctx, s.listingOf(listed, t)))
		if t.ID == b.Task {
			v.Here = append(v.Here, s.agentHere(ctx, t))
			v.Reach = append(v.Reach, taskReach(t, b.Repo)...)
		}
	}
	here := s.hereOf(ctx, key)
	seat := screenHand{}
	if p := here.Screen.Person; p != "" {
		v.Here = append(v.Here, personHere(ctx, p, here.Screen.Name))
		seat = screenHand{Holder: cmp.Or(here.Screen.Name, string(p)), Yours: p == personOf(ctx)}
	}
	v.Here = append(v.Here, sshHereRows(ctx, here.SSH)...)
	ran := s.heldCommands(ctx, key, b.Allows(personOf(ctx), domain.ActEnter) == nil)
	who := s.ranWords(ctx, ran)
	v.Commands = endedCommands(ran, who)
	if v.Row.Runs() {
		v.Here = append(v.Here, commandsHere(ran, who, b.Task, s.now())...)
	}
	if v.Row.Repo != "" {
		v.Reach = append([]reachRow{{What: v.Row.Repo, From: "repository settings"}}, v.Reach...)
	}
	v.Reach = append(v.Reach, s.boxHostReach(ctx, key)...)
	why := heldAsleepWords(b) + "."
	v.Screen = boxWell{Address: "/api/boxes/" + id + "/screen/address", Hand: "/api/boxes/" + id + "/screen/hand", Box: string(domain.MainBox), Opens: v.Row.Runs(), Steers: v.Row.Mine, Why: why, Seat: seat}
	v.Shell = boxWell{Address: "/api/boxes/" + id + "/shell", Box: string(domain.MainBox), Opens: v.Row.Runs() && v.Row.Mine, Why: why}
	if v.Row.Runs() {
		v.Screen.Why = "You are watching the screen of Box " + string(b.Name) + "."
		v.Shell.Why = boxSentence(domain.NamedBox{Name: domain.MainBox, State: domain.BoxReady}, true)
	}
	if !v.Row.Mine {
		v.Shell.Why = "Only " + v.Row.By + ", who made Box " + string(b.Name) + ", opens a shell in it."
	}
}

func happenedRows(notes map[string]domain.BoxNote) []happenedRow {
	told := slices.DeleteFunc(slices.Clone(domain.BoxNotes), func(phase string) bool { _, ok := notes[phase]; return !ok })
	slices.SortStableFunc(told, func(a, b string) int { return notes[b].At.Compare(notes[a].At) })
	rows := make([]happenedRow, len(told))
	for i, phase := range told {
		rows[i] = happenedRow{What: domain.BoxNoteWords(phase, notes[phase].Detail), When: when(notes[phase].At)}
	}
	return rows
}

// taskBoxPage fills v, the page of a Box of a task's own: the task, its agent and whoever holds the screen, its
// repository, and the task's screen and shell, which whoever may steer the task steers and enters.
func (s *server) taskBoxPage(ctx context.Context, v *boxPageView, tasks []domain.BoxedTask) {
	i := slices.IndexFunc(tasks, func(t domain.BoxedTask) bool { return string(t.Task.ID) == v.Row.Task })
	if i < 0 {
		return
	}
	t := tasks[i].Task
	v.Tasks = []boxTaskRow{s.taskRowOf(ctx, s.listingOf(s.listingsOf(ctx, []domain.Task{t}), t))}
	if t.State.Live() {
		v.Here = append(v.Here, s.agentHere(ctx, t))
	}
	rows, err := s.eventsAfter(ctx, t.ID, 0)
	hand := screenHand{}
	if err == nil {
		hand = s.screenHandOf(ctx, rows)
	}
	if hand.Holder != "" {
		v.Here = append(v.Here, hereRow{Who: cmp.Or(yourName(hand.Yours), hand.Holder), Through: "Screen", State: "has the screen", Kind: "working"})
	}
	v.Here = append(v.Here, sshHereRows(ctx, s.hereOf(ctx, t.ID).SSH)...)
	v.Reach = append([]reachRow{{What: string(t.Repo.Path), From: "repository settings"}}, s.boxHostReach(ctx, t.ID)...)
	steers := sightOf(ctx).Refusal(t.Repo) == ""
	box := domain.NamedBox{Name: v.Row.Box, State: v.Row.box}
	base := "/api/tasks/" + string(t.ID)
	v.Screen = boxWell{Address: base + "/box-screen/address", Hand: base + "/box-screen/hand", Box: string(v.Row.Box), Opens: v.Row.Runs(), Steers: steers, Why: screenSentence(box, true), Seat: hand}
	v.Shell = boxWell{Address: base + "/box-shell", Box: string(v.Row.Box), Opens: v.Row.Runs() && steers, Why: boxSentence(box, true)}
	if !steers {
		v.Shell.Why = "Only whoever may steer task " + string(t.ID) + " opens a shell in its Box."
	}
}

// tasksIn are the tasks that worked in the held Box key.
func tasksIn(tasks []domain.BoxedTask, key domain.TaskID) []domain.Task {
	var in []domain.Task
	for _, t := range tasks {
		if t.Task.InBox == key {
			in = append(in, t.Task)
		}
	}
	return in
}

// taskReach is the repository of t, working in a held Box made for own, whose settings the Box reaches while t works:
// none beside own's, which the Box lists already.
func taskReach(t domain.Task, own domain.Repo) []reachRow {
	if t.Repo.Path == own.Path {
		return nil
	}
	return []reachRow{{What: string(t.Repo.Path), From: "task " + string(t.ID) + "'s repository settings"}}
}

func yourName(yours bool) string {
	if yours {
		return "You"
	}
	return ""
}

// agentHere is the agent of t, which works in the Box while t lives.
func (s *server) agentHere(ctx context.Context, t domain.Task) hereRow {
	r := rowOf(domain.TaskListing{Task: t}, s.now(), s.namesOf(ctx, t.StartedBy))
	return hereRow{Who: cmp.Or(t.Harness, "agent") + " · " + r.Title, Through: "task " + string(t.ID) + ", started by " + r.Who, State: r.stateWord(), Kind: r.glyph()}
}

// personHere is the person who holds the Box's screen.
func personHere(ctx context.Context, p domain.Person, name string) hereRow {
	if p == personOf(ctx) {
		name = "You"
	}
	return hereRow{Who: name, Through: "Screen", State: "has the screen", Kind: "working"}
}

// hereAnswer is who holds a Box's screen and who has ssh open into it, which only the replica with its link knows.
type hereAnswer struct {
	Screen seatAnswer                `json:"screen"`
	SSH    []conversation.SSHSession `json:"ssh"`
}

// hereOf is who is in the Box under seat key: the replica with the link answers, and another asks it.
func (s *server) hereOf(ctx context.Context, key domain.TaskID) hereAnswer {
	if s.deps.Terms != nil {
		if holder, here, err := s.deps.Terms.TermHolder(ctx, key); err == nil && !here {
			return peers{secret: s.cfg.InternalSecret}.HereAt(ctx, holder, key, personOf(ctx))
		}
	}
	return s.hereLocal(key)
}

func (s *server) hereLocal(key domain.TaskID) hereAnswer {
	person, name := s.screenSeat.Holder(key)
	return hereAnswer{Screen: seatAnswer{Person: person, Name: name}, SSH: s.sshOpen.List(key)}
}

func (s *server) hereHere(w http.ResponseWriter, _ *http.Request, key domain.TaskID) {
	writeJSON(w, http.StatusOK, s.hereLocal(key))
}

// sshHereRows is one row per person and Box with ssh among open, and one per Shell tab, in the order they were opened.
func sshHereRows(ctx context.Context, open []conversation.SSHSession) []hereRow {
	type seat struct {
		p   domain.Person
		box domain.BoxName
	}
	var order []seat
	count, names := map[seat]int{}, map[seat]string{}
	var shells []hereRow
	for _, o := range open {
		k, name := seat{o.Person, o.Box}, cmp.Or(yourName(o.Person == personOf(ctx)), o.Name, string(o.Person))
		if o.Shell {
			shells = append(shells, hereRow{Who: name, Through: "Shell tab · " + string(o.Box), State: "since " + when(o.Since), Kind: "working"})
			continue
		}
		if count[k] == 0 {
			order = append(order, k)
			names[k] = name
		}
		count[k]++
	}
	rows := make([]hereRow, 0, len(order)+len(shells))
	for _, k := range order {
		state := "has ssh open"
		if n := count[k]; n > 1 {
			state = "has ssh open, " + strconv.Itoa(n) + " sessions"
		}
		rows = append(rows, hereRow{Who: names[k], Through: "ssh · " + string(k.box), State: state, Kind: "working"})
	}
	return append(rows, shells...)
}

// listingOf is t's listing among listed, or a bare one when the read left it out.
func (s *server) listingOf(listed map[domain.TaskID]domain.TaskListing, t domain.Task) domain.TaskListing {
	if l, ok := listed[t.ID]; ok {
		l.Task = t
		return l
	}
	return domain.TaskListing{Task: t}
}

func (s *server) taskRowOf(ctx context.Context, it domain.TaskListing) boxTaskRow {
	t := it.Task
	r := rowOf(it, s.now(), s.namesOf(ctx, t.StartedBy))
	text, href := leadResult(it)
	return boxTaskRow{Href: "/tasks/" + string(t.ID), Title: r.Title, State: r.stateWord(), Kind: r.glyph(), By: r.Who, Result: text, ResultHref: href}
}
