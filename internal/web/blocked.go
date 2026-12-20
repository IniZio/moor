package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// BlockedRequests is what the Run page reads and does with a task's blocked requests.
type BlockedRequests interface {
	BlockedRequests(ctx context.Context, task domain.TaskID) ([]domain.BlockedRequest, error)
	AllowForTask(ctx context.Context, ids []domain.BlockedID, by domain.Person) error
	// AllowTaskSpec writes the request's line into the spec the task runs from, which this run gets at once.
	AllowTaskSpec(ctx context.Context, ids []domain.BlockedID, by domain.Person) (domain.TaskSpecAllow, error)
	Dismiss(ctx context.Context, ids []domain.BlockedID, by domain.Person) error
	// DismissForRepo dismisses the requests for every task on their repositories.
	DismissForRepo(ctx context.Context, ids []domain.BlockedID, by domain.Person) error
	// NotifyAgain undoes a dismissal of the requests.
	NotifyAgain(ctx context.Context, ids []domain.BlockedID, by domain.Person) error
}

// blockedRowView is one entry. State replaces Allow once decided; InSettings makes it a link to settings. Choices are
// the Allow choices the row offers, none once decided.
type blockedRowView struct {
	ID      string
	Request string
	// Shown is the request under its host's head, which names the host already.
	Shown      string
	Times      string
	State      string
	Choices    []allowOption
	InSettings bool
	// Menu draws the Allow menu, which a dismissed row keeps with Again, its Notify again, in place of Don't notify.
	Menu, Again bool
	// Repo names the task's repository in the Don't notify group.
	Repo string
}

// menu is the row's Allow menu, whose items post to url and draw the row again in its place.
func (b blockedRowView) menu(url string) allowMenuView {
	m := allowMenuView{ID: "allow-" + b.ID, Post: url, Target: "#blocked-row-" + b.ID, Swap: "outerHTML", Again: b.Again, Quiet: quietChoices(b.Repo)}
	for _, c := range b.Choices {
		m.Allow = append(m.Allow, menuChoice{Label: c.Label, Says: c.Says, Vals: blockedVals(c.Action, false)})
	}
	return m
}

// allowOption is one choice of Allow on a blocked row: the action the button posts, its label, what it grants on the
// row it is drawn on, which rows offer it, and what pressing it does.
type allowOption struct {
	Action, Label, Says string
	offers              func(domain.BlockedRequest) bool
}

// allowOptions are the Allow choices, in the order a row shows them: the widest first. Always, an org settings line, is gone: a grant
// lives on a spec.
var allowOptions = []allowOption{
	{"allow_repo", "This repository", "", domain.BlockedRequest.AllowsForRepo},
	{"allow_task_spec", "This saved task", "", domain.BlockedRequest.AllowsForTaskSpec},
	{"allow_task", "This task", "", domain.BlockedRequest.AllowsForTask},
}

// orgRuleOf is the name of the org rule that covers a host and port, empty when none does or the rules are unread.
type orgRuleOf func(host string, port int) string

func (f orgRuleOf) of(host string, port int) string {
	if f == nil {
		return ""
	}
	return f(host, port)
}

// orgRules reads the org rules once for a page or an answer. Unread, no rule covers anything: the POST still refuses.
func (s *server) orgRules(ctx context.Context) orgRuleOf {
	if s.deps.RepoSpecs == nil {
		return nil
	}
	f, err := s.deps.RepoSpecs.OrgRules(ctx)
	if err != nil {
		log.Printf("org rules: %v", err)
		return nil
	}
	return f
}

// choicesOf are the options b offers on t, each saying what it grants. The repository is not one when an org rule
// covers b's host: the repository's settings may not name it, as AllowBlocked refuses.
func choicesOf(b domain.BlockedRequest, t domain.Task, org orgRuleOf) []allowOption {
	var out []allowOption
	for _, c := range allowOptions {
		if c.Action == "allow_repo" && org.of(b.Host, b.Port) != "" || !c.offers(b) {
			continue
		}
		c.Label = c.labelOn(t)
		c.Says = grantSays(c.Action, domain.BlockedHost{Host: b.Host, Port: b.Port}.Name(), []domain.BlockedRequest{b}, t)
		out = append(out, c)
	}
	return out
}

// labelOn is the choice's label on t's rows. A prompt task's spec is its own, which its re-runs read, so the saved
// task choice is the task there.
func (c allowOption) labelOn(t domain.Task) string {
	if c.Action == "allow_task_spec" && t.Spec == nil {
		return "This task"
	}
	return c.Label
}

// blockedHostView is one host's group. Its Rows are the entries it sums, each with its own Allow.
type blockedHostView struct {
	ID       string
	Name     string
	Requests string
	Methods  string
	Reason   string
	Seen     string
	// Note says why Allow for the repository is left out of a request of this host, and where to go instead.
	Note string
	Rows []blockedRowView
}

// blockedView groups the refusals: Hosts are the first shownHosts, More the rest, and Title counts the open ones.
type blockedView struct {
	Title string
	Hosts []blockedHostView
	More  []blockedHostView
	Rows  []blockedRowView
}

// line is the fold's one line: how many requests were blocked, then the hosts, such as "2 requests were blocked ·
// x.ai", with the third host on counted.
func (v blockedView) line() string {
	names := make([]string, 0, len(v.Hosts)+len(v.More))
	for _, h := range slices.Concat(v.Hosts, v.More) {
		names = append(names, h.Name)
	}
	if len(names) > 2 {
		names = append(names[:2], strconv.Itoa(len(names)-2)+" more")
	}
	if len(names) == 0 {
		return v.Title
	}
	return v.Title + " · " + strings.Join(names, ", ")
}

// shownHosts is how many groups the page shows before it folds the rest. The proxy cannot tell the refusals that
// failed a command from background traffic, so the page claims only the order they were first seen in.
const shownHosts = 8

// decidedText is the state a decided row shows in place of Allow. A row allowed always, an org settings line made
// before that choice was removed, still links to settings.
var decidedText = map[domain.Decision]string{
	domain.Allowed:         "Allowed always, in settings",
	domain.AllowedForTask:  "Allowed for this task",
	domain.AllowedRepo:     "Allowed for this repository",
	domain.AllowedTaskSpec: "Allowed for this saved task",
	domain.Dismissed:       "Dismissed",
	domain.DismissedRepo:   "Dismissed for this repository",
}

// blockedRowOf is b's row on t's page, each choice saying what it grants for b alone.
func blockedRowOf(b domain.BlockedRequest, t domain.Task, org orgRuleOf) (row blockedRowView, open bool) {
	row = blockedRowView{ID: strconv.FormatInt(int64(b.ID), 10), Request: b.Request(), Shown: shownRequest(b), Times: strconv.Itoa(b.Count) + "×", Repo: t.Repo.Name()}
	if b.Quiet() {
		row.State, row.Choices, row.Menu, row.Again = decidedText[b.Decision], choicesOf(b, t, org), true, true
		return row, false
	}
	if text, ok := decidedText[b.Decision]; ok {
		row.State, row.InSettings = decidedOn(text, b.Decision, t.Spec == nil), b.Decision == domain.Allowed
		return row, false
	}
	row.Choices = choicesOf(b, t, org)
	row.Menu = len(row.Choices) > 0 || b.Reviewable()
	if len(row.Choices) == 0 {
		row.State = notAllowable(b, t.Spec == nil)
	}
	return row, true
}

// orgCoversNote is the line a host shows when the org rule covers it: a repository cannot name it, so the path goes on
// the rule, or on the task's spec when one of the host's requests may be allowed there, which is the task's own when
// prompt.
func orgCoversNote(rule string, h domain.BlockedHost, prompt bool) string {
	note := "The org rule " + rule + " covers " + h.Host + "; add the path there in Settings"
	if slices.ContainsFunc(h.Entries, func(b domain.BlockedRequest) bool { return b.Decision == domain.Undecided && b.AllowsForTaskSpec() }) {
		note += ", or allow it for " + ownOrSaved(prompt)
	}
	return note + "."
}

// ownOrSaved names the spec a task runs from: the task itself when it has no saved task.
func ownOrSaved(prompt bool) string {
	if prompt {
		return "this task"
	}
	return "this saved task"
}

// decidedOn is the state a decided row shows: an own spec's line is the task's, as no saved task holds it.
func decidedOn(text string, d domain.Decision, prompt bool) string {
	if d == domain.AllowedTaskSpec {
		return "Allowed for " + ownOrSaved(prompt)
	}
	return text
}

func blockedHostOf(i int, h domain.BlockedHost, t domain.Task, org orgRuleOf) blockedHostView {
	v := blockedHostView{ID: "blocked-host-" + strconv.Itoa(i), Name: h.Name(), Requests: plural(h.Requests, "request"), Reason: h.Reason, Seen: "at " + hhmm(h.FirstAt)}
	for _, m := range h.Methods {
		v.Methods += ", " + string(m)
	}
	v.Methods = strings.TrimPrefix(v.Methods, ", ")
	if hhmm(h.LastAt) != hhmm(h.FirstAt) {
		v.Seen = "first " + hhmm(h.FirstAt) + ", last " + hhmm(h.LastAt)
	}
	for _, b := range h.Entries {
		row, _ := blockedRowOf(b, t, org)
		v.Rows = append(v.Rows, row)
	}
	if rule := org.of(h.Host, h.Port); rule != "" && slices.ContainsFunc(h.Entries, func(b domain.BlockedRequest) bool { return b.Decision == domain.Undecided && b.AllowsForRepo() }) {
		v.Note = orgCoversNote(rule, h, t.Spec == nil)
	}
	return v
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// blockedOf groups t's list by host and titles it by its open count.
func blockedOf(list []domain.BlockedRequest, t domain.Task, org orgRuleOf) blockedView {
	var v blockedView
	open := 0
	for _, b := range list {
		row, isOpen := blockedRowOf(b, t, org)
		if isOpen {
			open++
		}
		v.Rows = append(v.Rows, row)
	}
	hosts := domain.BlockedHosts(list)
	for i, h := range hosts {
		if i < shownHosts {
			v.Hosts = append(v.Hosts, blockedHostOf(i, h, t, org))
		} else {
			v.More = append(v.More, blockedHostOf(i, h, t, org))
		}
	}
	switch open {
	case 0:
		v.Title = "Blocked requests, all allowed"
	case 1:
		v.Title = "1 request was blocked"
	default:
		v.Title = strconv.Itoa(open) + " requests were blocked"
	}
	return v
}

// notAllowable says why a row has no Allow: a merge never passes, a refused push says which push guard it met,
// a push to a protected branch names the branch and the pattern, a GraphQL mutation goes on the rule's list, and
// anything else needs a rule a person writes in settings. A forge refusal of a task on its own spec is lifted by the
// agent's proposed change to that spec; a saved spec's task cannot have one applied to its run yet.
func notAllowable(b domain.BlockedRequest, own bool) string {
	if b.Reason == domain.DenyForge && own {
		return "Given when the agent's proposed change to the saved task was applied"
	}
	if b.Reason == domain.DenyPush || (b.Reason == domain.DenyProtected && b.Detail != "") {
		return b.Detail
	}
	if advice, ok := domain.ListAdvice(b.Detail); ok && b.Reason == domain.DenyRequest {
		return advice
	}
	if advice, ok := domain.GraphQLAdvice(b.Detail); ok && b.Reason == domain.DenyGraphQL {
		return advice
	}
	if text, ok := notAllowableText[b.Reason]; ok {
		return text
	}
	return "Needs a rule in settings"
}

var notAllowableText = map[domain.DenyReason]string{
	domain.DenyMerge:     "Merging is never allowed",
	domain.DenyGraphQL:   "Edit graphql_mutations in settings",
	domain.DenyProtected: "A protected branch takes no push from a task: edit protected_branches in settings",
	domain.DenyShadow:    "A Try only reads GitHub",
	domain.DenyForge:     "Give GitHub read access in the saved task, or pick it on a new task",
}

// blockedList reads the task's blocked requests for a page. A failed read draws the page without them.
func (s *server) blockedList(ctx context.Context, id domain.TaskID) []domain.BlockedRequest {
	if s.deps.Blocked == nil {
		return nil
	}
	list, err := s.deps.Blocked.BlockedRequests(ctx, id)
	if err != nil {
		log.Printf("blocked requests of %s: %v", id, err)
	}
	return list
}

type jsonBlockedHost struct {
	Name     string    `json:"name"`
	Host     string    `json:"host"`
	Port     int       `json:"port"`
	Requests int       `json:"requests"`
	Methods  []string  `json:"methods"`
	Reason   string    `json:"reason"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
	Entries  []int64   `json:"entries"`
}

// jsonBlockedHostsOf is the grouped view of the entries, in the order each host was first refused.
func jsonBlockedHostsOf(list []domain.BlockedRequest) []jsonBlockedHost {
	hosts := domain.BlockedHosts(list)
	out := make([]jsonBlockedHost, len(hosts))
	for i, h := range hosts {
		out[i] = jsonBlockedHost{Name: h.Name(), Host: h.Host, Port: h.Port, Requests: h.Requests, Methods: []string{}, Reason: h.Reason, FirstAt: h.FirstAt, LastAt: h.LastAt, Entries: []int64{}}
		for _, m := range h.Methods {
			out[i].Methods = append(out[i].Methods, string(m))
		}
		for _, b := range h.Entries {
			out[i].Entries = append(out[i].Entries, int64(b.ID))
		}
	}
	return out
}

type jsonBlocked struct {
	ID       int64     `json:"id"`
	Proxy    string    `json:"proxy"`
	Request  string    `json:"request"`
	Reason   string    `json:"reason"`
	Detail   string    `json:"detail,omitempty"`
	Rule     string    `json:"rule,omitempty"`
	Entry    string    `json:"entry,omitempty"`
	Count    int       `json:"count"`
	LastAt   time.Time `json:"last_at"`
	Decision string    `json:"decision"`
}

func jsonBlockedOf(list []domain.BlockedRequest) []jsonBlocked {
	out := make([]jsonBlocked, len(list))
	for i, b := range list {
		out[i] = jsonBlocked{ID: int64(b.ID), Proxy: string(b.Proxy), Request: b.Request(), Reason: string(b.Reason), Detail: b.Detail, Rule: b.Rule, Entry: b.Entry, Count: b.Count, LastAt: b.LastAt, Decision: string(b.Decision)}
	}
	return out
}

// decideBlocked serves POST /api/tasks/{id}/blocked/{bid} with the action of an Allow choice or dismiss, as JSON or a
// form, on the task's request bid. A page gets the row's new cell and a toast.
func (s *server) decideBlocked(w http.ResponseWriter, r *http.Request) {
	bid, err := strconv.ParseInt(chi.URLParam(r, "bid"), 10, 64)
	on := func(b domain.BlockedRequest) bool { return int64(b.ID) == bid }
	if err != nil || s.deps.Blocked == nil || !slices.ContainsFunc(s.blockedList(r.Context(), taskID(r)), on) {
		http.NotFound(w, r)
		return
	}
	s.decideAll(w, r, []domain.BlockedID{domain.BlockedID(bid)})
}

func (s *server) decideAll(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID) {
	by, action := personOf(r.Context()), actionOf(w, r)
	if q, ok := quietActions[action]; ok {
		if err := q.press(s.deps.Blocked, r.Context(), ids, by); err != nil {
			blockedError(w, r, err)
			return
		}
		s.decided(w, r, q.msg, map[string]string{"decision": string(q.decision)})
		return
	}
	press, ok := map[string]func(http.ResponseWriter, *http.Request, []domain.BlockedID, domain.Person){
		"allow_task": s.allowTask, "allow_repo": s.allowRepo, "allow_task_spec": s.allowTaskSpec,
	}[action]
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The action is allow_task, allow_repo, allow_task_spec, dismiss, dismiss_repo or notify_again."})
		return
	}
	press(w, r, ids, by)
}

// allowTask allows the request an ask list holds for its task alone.
func (s *server) allowTask(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID, by domain.Person) {
	if err := s.deps.Blocked.AllowForTask(r.Context(), ids, by); err != nil {
		blockedError(w, r, err)
		return
	}
	msg := "Allowed for task #" + string(taskID(r)) + " only. It ends with the task; settings are unchanged."
	s.decided(w, r, msg, map[string]string{"decision": string(domain.AllowedForTask)})
}

// allowTaskSpec saves the request's line to the spec the task runs from. Its toast names the version.
func (s *server) allowTaskSpec(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID, by domain.Person) {
	got, err := s.deps.Blocked.AllowTaskSpec(r.Context(), ids, by)
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &stale), errors.Is(err, domain.ErrStaleSettings):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The saved task changed while saving. Choose Allow again."})
		return
	case errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	case err != nil:
		blockedError(w, r, err)
		return
	}
	msg := fmt.Sprintf("Added %s to %s as v%d. This task uses it from now on.", got.Line.Host, got.File, got.Version)
	s.decided(w, r, msg, map[string]any{"decision": string(domain.AllowedTaskSpec), "file": got.File, "version": got.Version})
}

// allowRepo saves the request to the spec of the task's repository. Its toast names the version, which every task on
// the repository reads at its next policy read.
func (s *server) allowRepo(w http.ResponseWriter, r *http.Request, ids []domain.BlockedID, by domain.Person) {
	if s.deps.RepoSpecs == nil {
		http.NotFound(w, r)
		return
	}
	got, err := s.deps.RepoSpecs.AllowBlocked(r.Context(), ids, by)
	var invalid *domain.InvalidSettingsError
	var stale *domain.StaleSettingsError
	switch {
	case errors.As(err, &invalid), errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": s.repoRefusal(r.Context(), taskID(r), ids)})
		return
	case errors.As(err, &stale):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This repository's settings changed while saving. Choose Allow again."})
		return
	case err != nil:
		blockedError(w, r, err)
		return
	}
	names := make([]string, len(got.Hosts))
	for i, h := range got.Hosts {
		names[i] = h.String()
	}
	msg := fmt.Sprintf("Added %s to the settings of %s as v%d. Its running tasks use it from now on.", strings.Join(names, ", "), got.Repo.Path, got.Version)
	s.decided(w, r, msg, map[string]any{"decision": string(domain.AllowedRepo), "version": got.Version})
}

// repoRefusal says why the repository cannot take the requests: the org rule that covers a host, and where to go
// instead, or else that its settings may not name them.
func (s *server) repoRefusal(ctx context.Context, task domain.TaskID, ids []domain.BlockedID) string {
	org := s.orgRules(ctx)
	for _, b := range s.blockedList(ctx, task) {
		if !slices.Contains(ids, b.ID) {
			continue
		}
		if rule := org.of(b.Host, b.Port); rule != "" {
			return orgCoversNote(rule, domain.BlockedHost{Host: b.Host, Entries: []domain.BlockedRequest{b}}, false)
		}
	}
	return "This request cannot be allowed for the repository: its settings may not name it."
}

func actionOf(w http.ResponseWriter, r *http.Request) string {
	if r.Header.Get("Content-Type") != "application/json" {
		return r.FormValue("action")
	}
	var in struct {
		Action string `json:"action"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProxyBody)).Decode(&in)
	return in.Action
}

// answer gives a page a toast and anything else the body in JSON.
func answer(w http.ResponseWriter, r *http.Request, msg string, body any) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusOK, body)
		return
	}
	w.Header().Set("HX-Reswap", "none")
	render(w, r, http.StatusOK, toastResponse(toastOK, msg))
}

func blockedError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, domain.ErrRefused):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This request cannot be allowed from here: it needs a rule written in settings, or it merges."})
	case errors.Is(err, domain.ErrStaleSettings):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Settings changed while saving. Choose Allow again."})
	default:
		serverError(w, r, err)
	}
}

// shownRequest is the request without its host, which the head above it names: its method and path. A request with no
// path, a tunnel, keeps its host, as nothing else would name it.
func shownRequest(b domain.BlockedRequest) string {
	if b.Path == "" {
		return strings.TrimSpace(b.Request())
	}
	return strings.TrimSpace(string(b.Method) + " " + b.Path)
}
