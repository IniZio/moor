package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// TaskStarter starts tasks for people.
type TaskStarter interface {
	StartByPerson(ctx context.Context, in task.StartInput) (task.Outcome, error)
}

// TaskReader reads tasks and hands out their numbers.
type TaskReader interface {
	ListTasks(ctx context.Context, f domain.TaskFilter) (domain.TaskList, error)
	// Starters lists the people who started tasks in the scope of f, which is its Spec and FromPrompt.
	// TaskCounts counts the tasks of each repository in sight, and those of them that are live.
	TaskCounts(ctx context.Context, sight domain.Sight) ([]domain.RepoTaskCount, error)
	NextTaskID(ctx context.Context) (domain.TaskID, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	// ByKey is the task an event started under key, and domain.ErrNotFound when none did.
	ByKey(ctx context.Context, key domain.TaskKey) (domain.Task, error)
	HasNewer(ctx context.Context, t domain.Task) (bool, error)
	RunAhead(ctx context.Context, t domain.Task) (domain.Task, bool, error)
	// StartedBy lists the tasks task_start handed the task parent, oldest first: those it started, and those running
	// already that a start answered with.
	StartedBy(ctx context.Context, parent domain.TaskID) ([]domain.Task, error)
	Versions(ctx context.Context, id domain.TaskID) ([]domain.ResultVersion, error)
	// EventsAfter lists up to limit event rows of a task above seq, in seq order.
	EventsAfter(ctx context.Context, id domain.TaskID, after int64, limit int) ([]domain.EventRow, error)
	// NewestNote is the task's newest note of the phase, and false when it has none.
	NewestNote(ctx context.Context, id domain.TaskID, phase string) (domain.EventRow, bool, error)
	// TaskStamp changes whenever a task the sight sees is created or written.
	TaskStamp(ctx context.Context, sight domain.Sight) (string, error)
}

const (
	// listLimit is the size of the page the HTTP API gives when no limit is passed.
	listLimit = 200
	// toolListLimit is listLimit for the MCP tool, whose reader keeps every line in its context.
	toolListLimit = 30
	// pageSize is how many rows the Tasks screen loads at a time.
	pageSize = 50
	// maxListLimit is the most a caller may ask for at once. The screen's refresh asks for as many rows as it holds.
	maxListLimit = 1000
)

const (
	msgEmptyPrompt = "Write what the agent should do first."
	msgWaitNoBox   = "Wait is for a Box that has a task in it: name that Box with box, or leave wait out."
)

func notAllowed(path domain.RepoPath) string { return domain.NotInstalled(path) }

type jsonRepo struct {
	Host string `json:"host"`
	Path string `json:"path"`
}

type jsonTask struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	State      string   `json:"state"`
	Group      string   `json:"group"`
	Repository jsonRepo `json:"repository"`
	Spec       string   `json:"spec"`
	StartedBy  string   `json:"started_by"`
	// StartedByLogin is the forge login of a StartedBy that is a forge account, which StartedBy keeps as its key.
	StartedByLogin string       `json:"started_by_login,omitempty"`
	ReplacedBy     string       `json:"replaced_by,omitempty"`
	CreatedAt      time.Time    `json:"created_at"`
	EndedAt        *time.Time   `json:"ended_at"`
	Outputs        []jsonOutput `json:"outputs"`
	// Why is what holds the task for the person, set only on the for=you list.
	Why string `json:"why,omitempty"`
	// ArmRun is the id of the task a Try started that this task belongs to, left out for a task no Try measures.
	ArmRun string `json:"arm_run,omitempty"`
}

type jsonOutput struct {
	Kind  string    `json:"kind"`
	URL   string    `json:"url"`
	Title string    `json:"title,omitempty"`
	Draft bool      `json:"draft,omitempty"`
	At    time.Time `json:"at"`
}

func jsonOutputsOf(list []domain.Output) []jsonOutput {
	out := make([]jsonOutput, len(list))
	for i, o := range list {
		out[i] = jsonOutput{Kind: string(o.Kind), URL: o.URL, Title: o.Title, Draft: o.Draft, At: o.At}
	}
	return out
}

func jsonTaskOf(it domain.TaskListing, n personNames) jsonTask {
	t := it.Task
	out := jsonTask{
		ID: string(t.ID), Title: taskTitle(t), State: t.State.String(), Group: string(t.State.Group()),
		Repository: jsonRepo{Host: string(t.Repo.Host), Path: string(t.Repo.Path)},
		StartedBy:  string(t.StartedBy), StartedByLogin: n.login(t.StartedBy), ReplacedBy: string(it.ReplacedBy), ArmRun: string(t.ArmRun), CreatedAt: t.CreatedAt, Outputs: jsonOutputsOf(it.Outputs),
	}
	if t.Spec != nil {
		out.Spec = string(t.Spec.Name)
	}
	if !t.EndedAt.IsZero() {
		out.EndedAt = &t.EndedAt
	}
	return out
}

// parseFilter reads the query of GET /api/tasks, within what the person sees, with limit tasks to a page unless the
// query has its own. before is the next cursor of the page before. The task_list tool sends state, limit and before. A
// value left empty narrows nothing, as a form sends it.
func parseFilter(ctx context.Context, q url.Values, limit int) (domain.TaskFilter, error) {
	f := domain.TaskFilter{Spec: domain.SpecName(q.Get("spec")), Limit: limit, Sight: sightOf(ctx)}
	if text := q.Get("limit"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > maxListLimit {
			return f, fmt.Errorf("limit is a number from 1 to %d, or left out", maxListLimit)
		}
		f.Limit = n
	}
	before, err := domain.ParseTaskCursor(q.Get("before"))
	if err != nil {
		return f, errors.New("before is the next of the page before, or left out")
	}
	f.Before = before
	switch q.Get("from") {
	case "":
	case "prompt":
		f.FromPrompt = true
	default:
		return f, errors.New("from is prompt, or left out")
	}
	f.ForYou = q.Get("for") == "you"
	f.Text = strings.TrimSpace(q.Get("q"))
	if text := q.Get("state"); text != "" {
		group, err := domain.ParseStateGroup(text)
		if err != nil {
			return f, fmt.Errorf("state: %w", err)
		}
		f.Group = group
	}
	return f, nil
}

func (s *server) listTasks(w http.ResponseWriter, r *http.Request) {
	size := listLimit
	if isHTMX(r) {
		size = pageSize
	}
	f, err := parseFilter(r.Context(), r.URL.Query(), size)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if isHTMX(r) {
		s.listFragment(w, r, f)
		return
	}
	out, more, next, err := s.taskRows(r.Context(), f)
	if err != nil {
		serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out, "more": more, "next": next})
}

// taskRows lists the tasks f names, whether more follow and the cursor that asks for them. For you lists the tasks of
// what waits on the person in their Inbox, in its order with why, and has no pages, so it never says more.
func (s *server) taskRows(ctx context.Context, f domain.TaskFilter) (rows []jsonTask, more bool, next string, err error) {
	var box domain.Inbox
	if f.ForYou {
		if box, _, err = s.inbox(ctx); err != nil {
			return nil, false, "", err
		}
		f.IDs = waitingTasks(box)
		if len(f.IDs) == 0 {
			return []jsonTask{}, false, "", nil
		}
		f.Limit, f.Before = len(f.IDs), domain.TaskCursor{}
	}
	list, err := s.deps.Tasks.ListTasks(ctx, f)
	if err != nil {
		return nil, false, "", fmt.Errorf("list tasks: %w", err)
	}
	items, why := list.Items, map[domain.TaskID]string{}
	if f.ForYou {
		items, why = waitingIn(box, list.Items)
	} else {
		more, next = list.More, list.Next.String()
	}
	out := make([]jsonTask, len(items))
	n := s.namesOf(ctx, startersOf(items)...)
	for i, it := range items {
		out[i] = s.jsonTaskRead(it, n)
		out[i].Why = why[it.Task.ID]
	}
	return out, more, next, nil
}

type startBody struct {
	Repository string `json:"repository"`
	Prompt     string `json:"prompt"`
	Harness    string `json:"harness"`
	// Forge is what the task may do on its repository for this one run: the repository's default when left out, none when empty.
	Forge []string `json:"forge"`
	// Box is the caller's held Box the task works in, its name or id; empty for a task with Boxes of its own.
	Box string `json:"box"`
	// Wait lets the task queue behind the task working in Box, to start when that one ends, rather than be refused.
	Wait bool `json:"wait"`
	// Host is the host to run on, its name or id; empty for the default, or any when none is set.
	Host string `json:"host"`
}

// BoxStarts finds the held Box a person's task may start in now, and has the copy that holds its host's link start
// the tasks queued in its Boxes at once. Left nil, no start names a Box.
type BoxStarts interface {
	BoxToStartIn(ctx context.Context, by domain.Person, ref string, wait bool) (domain.Box, error)
	TakeBoxes(ctx context.Context, host domain.RunnerID)
}

// startBox is the held Box in names that its caller may start a task in, a zero Box for none, or why not.
func (s *server) startBox(ctx context.Context, in startBody) (domain.Box, error) {
	ref := strings.TrimSpace(in.Box)
	if ref == "" && in.Wait {
		return domain.Box{}, refusedStart(msgWaitNoBox)
	}
	if ref == "" {
		return domain.Box{}, nil
	}
	notFound := &startRefusal{http.StatusNotFound, "You have no Box named " + ref + "."}
	if s.deps.BoxStarts == nil {
		return domain.Box{}, notFound
	}
	b, err := s.deps.BoxStarts.BoxToStartIn(ctx, personOf(ctx), ref, in.Wait)
	var refused domain.BoxRefusal
	switch {
	case errors.As(err, &refused):
		return b, &startRefusal{http.StatusConflict, string(refused)}
	case errors.Is(err, domain.ErrNotBoxOwner):
		return b, &startRefusal{http.StatusForbidden, domain.ErrNotBoxOwner.Error()}
	case errors.Is(err, domain.ErrNotFound):
		return b, notFound
	case err != nil:
		return b, fmt.Errorf("box %s: %w", ref, err)
	}
	return b, nil
}

// readStart reads the repository and prompt a person gave, from a JSON body or from the form htmx sends.
func readStart(w http.ResponseWriter, r *http.Request) (startBody, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var in startBody
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "the body is not the JSON of a new task, repository and prompt", http.StatusBadRequest)
			return in, false
		}
		return in, true
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form could not be read", http.StatusBadRequest)
		return in, false
	}
	in = startBody{Repository: r.PostForm.Get("repository"), Prompt: r.PostForm.Get("prompt"), Harness: r.PostForm.Get("harness"), Box: r.PostForm.Get("box"), Wait: r.PostForm.Get("wait") != "", Host: r.PostForm.Get("host")}
	if f, sent := r.PostForm["forge"]; sent && f[0] != repoDefaultValue {
		in.Forge = []string{}
		if f[0] != "" {
			in.Forge = strings.Split(f[0], ",")
		}
	}
	return in, true
}

// forgeOf reads the forge actions a person picked for a task, refused as a spec's permissions would be.
func forgeOf(names []string) ([]domain.ForgeAction, error) {
	var out []domain.ForgeAction
	for _, n := range names {
		a, err := domain.ParseForgeAction(strings.TrimSpace(n))
		if err != nil {
			return nil, err //nolint:wrapcheck // the domain names the action
		}
		out = append(out, a)
	}
	return out, domain.ValidateForge(out) //nolint:wrapcheck // the domain names the action
}

// startRepo says why the repository chosen cannot start a task, with the status, or nothing when it can.
func (s *server) startRepo(ctx context.Context, text string) (domain.Repo, string, int) {
	repo, err := domain.ParseRepo(text)
	if err != nil {
		return repo, fmt.Sprintf("%q is not a repository, such as example-org/shop-web.", text), http.StatusUnprocessableEntity
	}
	list := s.deps.Repos.List(ctx)
	switch {
	case list.FetchedAt.IsZero():
		return repo, list.Note(s.now()), http.StatusUnprocessableEntity
	case !slices.Contains(list.Repos, repo):
		return repo, notAllowed(repo.Path), http.StatusUnprocessableEntity
	}
	if why := sightOf(ctx).StartRefusal(repo); why != "" {
		return repo, why, http.StatusForbidden
	}
	return repo, "", 0
}

// startRefusal is a start moor refuses, with the status the HTTP API answers it with.
type startRefusal struct {
	status int
	why    string
}

func (e *startRefusal) Error() string { return e.why }

func refusedStart(why string) error { return &startRefusal{http.StatusUnprocessableEntity, why} }

const (
	msgBadKey = "The key is at most 128 characters, with no control characters."
	maxKeyLen = 128
	// keyedTaskPrefix starts the id of a task started with a key; the numbered ids never do.
	keyedTaskPrefix = "key-"
)

// keyTaken refuses a key that already started a task, naming each input that task had otherwise.
func keyTaken(differs []string) string {
	what := strings.Join(differs, ", ")
	if n := len(differs); n > 1 {
		what = strings.Join(differs[:n-1], ", ") + " and " + differs[n-1]
	}
	return "That key already started a task with another " + what + ". Use a new key to start another."
}

// keyedTaskID is the same for the same person and key, so a start sent again finds its task, and a key of one person
// never reaches the task of another.
func keyedTaskID(by domain.Person, key string) domain.TaskID {
	sum := sha256.Sum256([]byte(string(by) + "\x00" + key))
	return domain.TaskID(keyedTaskPrefix + hex.EncodeToString(sum[:8]))
}

// validKey tells whether a person's key for a start is one the portal takes: short, with no control characters.
func validKey(key string) bool {
	key = strings.TrimSpace(key)
	return len(key) <= maxKeyLen && !strings.ContainsFunc(key, unicode.IsControl)
}

// startID is the id of the task a start makes: the next number, or with a key the id the key names.
func (s *server) startID(ctx context.Context, key string) (domain.TaskID, error) {
	key = strings.TrimSpace(key)
	switch {
	case key == "":
		id, err := s.deps.Tasks.NextTaskID(ctx)
		if err != nil {
			return "", fmt.Errorf("number the task: %w", err)
		}
		return id, nil
	case !validKey(key):
		return "", refusedStart(msgBadKey)
	}
	return keyedTaskID(personOf(ctx), key), nil
}

// begun is a task a start made, with the held Box it works in and, when it waits for that Box, the task it waits behind
// or that the Box is still being made.
type begun struct {
	domain.Task
	box    domain.Box
	behind domain.TaskID
	making bool
}

// beginTask is the one way a person's task starts, for the HTTP API and the MCP tool: the same checks and refusals,
// each a *startRefusal. A start sent again with the same key and inputs gives the task it made.
func (s *server) beginTask(ctx context.Context, in startBody, key string) (begun, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return begun{}, refusedStart(msgEmptyPrompt)
	}
	forge, err := forgeOf(in.Forge)
	if err != nil {
		return begun{}, refusedStart(err.Error())
	}
	repo, why, status := s.startRepo(ctx, strings.TrimSpace(in.Repository))
	if why != "" {
		return begun{}, &startRefusal{status, why}
	}
	box, host, err := s.startPlace(ctx, in)
	if err != nil {
		return begun{}, err
	}
	id, err := s.startID(ctx, key)
	if err != nil {
		return begun{}, err
	}
	start := task.StartInput{ID: id, Repo: repo, Prompt: prompt, By: personOf(ctx), Harness: strings.TrimSpace(in.Harness), RepoDefault: in.Forge == nil, InBox: box.Key, Host: host}
	if !start.RepoDefault {
		start.Forge = []domain.ForgeGrant{{Here: true, Actions: forge}}
	}
	out, err := s.deps.Start.StartByPerson(ctx, start)
	var taken *task.IDTakenError
	var unread *task.RepoSettingsError
	var cannotRun *domain.StartRefusedError
	switch {
	case errors.As(err, &unread):
		return begun{}, refusedStart(unread.Error())
	case errors.As(err, &cannotRun):
		return begun{}, refusedStart(cannotRun.Error())
	case errors.Is(err, domain.ErrBadHarness):
		return begun{}, refusedStart(msgBadHarness)
	case errors.As(err, &taken):
		return begun{}, refusedStart(keyTaken(taken.Differs))
	case err != nil:
		return begun{}, fmt.Errorf("start a task: %w", err)
	}
	if box.Key != "" {
		s.deps.BoxStarts.TakeBoxes(ctx, box.Host)
	}
	behind := domain.TaskID("")
	if in.Wait {
		behind = box.Task
	}
	return begun{out.Task, box, behind, in.Wait && box.State == domain.HeldBoxCreating}, nil
}

func (s *server) startTask(w http.ResponseWriter, r *http.Request) {
	in, ok := readStart(w, r)
	if !ok {
		return
	}
	started, err := s.beginTask(r.Context(), in, "")
	if refuseMissingKey(w, r, err) {
		return
	}
	var refused *startRefusal
	if errors.As(err, &refused) {
		refuseStartWith(w, r, refused.status, refused.why)
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	if !isHTMX(r) {
		writeJSON(w, http.StatusCreated, s.startReply(r.Context(), started))
		return
	}
	menu := s.withAgent(r.Context(), s.repoMenu(r.Context()))
	menu.Hero = r.PostForm.Get("hero") != ""
	if menu.Hero || started.box.Key != "" {
		w.Header().Set("HX-Redirect", "/tasks/"+string(started.ID))
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("HX-Trigger", "task-started")
	render(w, r, http.StatusOK, startedResponse(fmt.Sprintf("Started task #%s on %s.", started.ID, started.Repo.Path), menu))
}

// startReply is the JSON a start answers with: the task, its Box, and what it waits for: the task it waits behind, or
// the Box's making.
func (s *server) startReply(ctx context.Context, started begun) map[string]any {
	reply := map[string]any{"task": jsonTaskOf(domain.TaskListing{Task: started.Task}, s.namesOf(ctx))}
	if started.box.Key != "" {
		reply["box"] = started.box.Name
	}
	if started.behind != "" {
		reply["waits_behind"] = started.behind
	}
	if started.making {
		reply["waits_for_box"] = true
	}
	return reply
}

func refuseStartWith(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if !isHTMX(r) {
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	toastRefused(w, r, status, msg)
}
