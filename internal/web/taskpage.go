package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// taskLayout is how the Tasks list is grouped, which the query keeps in group. Repository is the default.
type taskLayout string

const (
	layoutRepo  taskLayout = "repo"
	layoutState taskLayout = "state"
	layoutFlat  taskLayout = "none"
)

// layouts are the views the View menu offers, in its order, with their words.
var layouts = []struct {
	Layout taskLayout
	Word   string
}{{layoutRepo, "Repository"}, {layoutState, "State"}, {layoutFlat, "No groups, newest first"}}

func layoutOf(q url.Values) taskLayout {
	if l := taskLayout(q.Get("group")); l == layoutState || l == layoutFlat {
		return l
	}
	return layoutRepo
}

// groupView is a run of rows under one head. Name is the head, Mono says it is a repository, and Note is the count
// line after it.
type groupView struct {
	Key, Name, Note string
	// Class is the group's mark: needs for a group that holds a task waiting on the person.
	Class string
	Mono  bool
	Rows  []rowView
}

// stateHeads are the heads of the by-state view, in the order the page shows them.
var stateHeads = []struct{ Key, Name string }{{"needs", "Needs you"}, {"working", "Working"}, {"ended", "Ended"}}

func stateKeyOf(r rowView) string {
	switch {
	case r.needsYou():
		return "needs"
	case r.Group == domain.GroupDone, r.Group == domain.GroupFailed, r.Group == domain.GroupCancelled:
		return "ended"
	}
	return "working"
}

// groupsOf gathers rows, which come newest first, into the groups of a layout. By repository the groups run by their
// newest task and by state they keep the fixed order; either way the rows keep theirs.
func groupsOf(rows []rowView, by taskLayout) []groupView {
	out := groupsByRepo(rows)
	if by == layoutState {
		out = groupsByState(rows)
	}
	for i := range out {
		out[i].Rows = nested(out[i].Rows)
		out[i].Note = groupNote(out[i].Rows, by)
		if by == layoutRepo {
			out[i].Class = "repo"
			if slices.ContainsFunc(out[i].Rows, rowView.needsYou) {
				out[i].Class = "needs"
			}
		}
	}
	return out
}

func groupsByState(rows []rowView) []groupView {
	var out []groupView
	for _, h := range stateHeads {
		in := slices.DeleteFunc(slices.Clone(rows), func(r rowView) bool { return stateKeyOf(r) != h.Key })
		if len(in) > 0 {
			out = append(out, groupView{Key: h.Key, Class: h.Key, Name: h.Name, Rows: in})
		}
	}
	return out
}

func groupsByRepo(rows []rowView) []groupView {
	var out []groupView
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.Repo]
		if !ok {
			i = len(out)
			at[r.Repo] = i
			out = append(out, groupView{Key: r.Repo, Name: r.Repo, Mono: true})
		}
		out[i].Rows = append(out[i].Rows, r)
	}
	return out
}

// groupNote counts a group's rows: by repository how many need the person and how many work, then all; by state all.
// A row counts as working only when its mark says so, so a waiting or queued task counts in the total alone.
func groupNote(rows []rowView, by taskLayout) string {
	if by == layoutState {
		return strconv.Itoa(len(rows))
	}
	var needs, working int
	for _, r := range rows {
		switch r.glyph() {
		case "needs":
			needs++
		case "working":
			working++
		}
	}
	var parts []string
	if needs > 0 {
		verb := "need"
		if needs == 1 {
			verb = "needs"
		}
		parts = append(parts, fmt.Sprintf("%d %s you", needs, verb))
	}
	if working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", working))
	}
	return strings.Join(append(parts, countText(len(rows))), " · ")
}

// listView is the part of the Tasks screen that the refresh replaces: the count and the rows. Count says the number of
// tasks that match the filter, not the number of rows loaded.
type listView struct {
	Count string
	Rows  []rowView
	Empty string
	// Older is the query that loads the page after the rows, and empty when none are left.
	Older string
	// Fresh is a list with no task in it and nothing to filter it by, so the page explains itself instead.
	Fresh bool
	// View is the layout the rows are drawn in; Groups holds them gathered when it is not flat.
	View   taskLayout
	Groups []groupView
}

// tasksView is everything the Tasks screen draws. Spec is the selected spec when one is, and SpecName names the
// selection when the organisation's home has no such spec any more.
type tasksView struct {
	Page     page
	Specs    []specEntry
	Spec     *specEntry
	SpecName string
	Prompt   bool
	Repos    repoMenu
	Filter   domain.TaskFilter
	List     listView
	// Stamp is the state of the task table the page was drawn from, which the stream tells changes against.
	Stamp string
}

func (s *server) now() time.Time {
	if s.deps.Now != nil {
		return s.deps.Now()
	}
	return time.Now()
}

// listQuery is the query of f's filters and of the view, which every link of the list carries.
func listQuery(f domain.TaskFilter, by taskLayout) url.Values {
	q := url.Values{}
	if f.Spec != "" {
		q.Set("spec", string(f.Spec))
	}
	if f.FromPrompt {
		q.Set("from", "prompt")
	}
	if f.Group != "" {
		q.Set("state", string(f.Group))
	}
	if f.Text != "" {
		q.Set("q", f.Text)
	}
	if by != layoutRepo {
		q.Set("group", string(by))
	}
	return q
}

// viewHref is the page of f in another layout.
func viewHref(f domain.TaskFilter, by taskLayout) string {
	if q := listQuery(f, by).Encode(); q != "" {
		return "/tasks?" + q
	}
	return "/tasks"
}

// olderQuery is the query that asks for more rows under f's filters, which is what the Older tasks link and its htmx
// request both send, and empty when none are left. A flat list asks for the page after the rows by cursor. A grouped
// list asks again for the rows it holds and a page more, since a page of older rows would not fall into its groups.
func olderQuery(f domain.TaskFilter, list domain.TaskList, by taskLayout) string {
	if !list.More {
		return ""
	}
	q := listQuery(f, by)
	if by == layoutFlat {
		q.Set("before", list.Next.String())
		return q.Encode()
	}
	loaded := len(list.Items)
	if loaded >= maxListLimit {
		return ""
	}
	q.Set("limit", strconv.Itoa(min(loaded+pageSize, maxListLimit)))
	return q.Encode()
}

func (s *server) listOf(r *http.Request, f domain.TaskFilter, by taskLayout) (listView, error) {
	ctx := r.Context()
	list, err := s.deps.Tasks.ListTasks(ctx, f)
	if err != nil {
		return listView{}, fmt.Errorf("list tasks: %w", err)
	}
	v := listView{Count: countText(list.Total), Older: olderQuery(f, list, by), Rows: make([]rowView, len(list.Items)), View: by}
	n := s.namesOf(ctx, startersOf(list.Items)...)
	for i, it := range list.Items {
		v.Rows[i] = s.rowFor(it, n)
	}
	s.markWaits(ctx, list.Items, v.Rows)
	s.markHeldRows(ctx, list.Items, v.Rows)
	s.markAsked(ctx, list.Items, v.Rows)
	s.markStarters(ctx, list.Items, v.Rows)
	v.Empty = "No tasks yet."
	if f.Text != "" {
		v.Empty = "No task matches the search."
	}
	v.Fresh = len(list.Items) == 0 && unfiltered(f)
	if by != layoutFlat {
		v.Groups = groupsOf(v.Rows, by)
	} else {
		v.Rows = nested(v.Rows)
	}
	return v, nil
}

// unfiltered tells whether f narrows nothing and starts at the newest.
func unfiltered(f domain.TaskFilter) bool {
	return f.Spec == "" && !f.FromPrompt && f.Text == "" && f.Before.IsZero()
}

// selected finds the left-list entry the filter's spec names, by spec name or by file for a file with no spec.
func selected(specs []specEntry, key string) *specEntry {
	for i := range specs {
		if specs[i].Name == key || (specs[i].Name == "" && specs[i].File == key) {
			return &specs[i]
		}
	}
	return nil
}

func (s *server) tasksPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("for") == "you" {
		http.Redirect(w, r, "/inbox", http.StatusFound)
		return
	}
	f, err := parseFilter(r.Context(), r.URL.Query(), pageSize)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v, err := s.tasksView(r, f)
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, tasksPage(v))
}

func (s *server) tasksView(r *http.Request, f domain.TaskFilter) (tasksView, error) {
	ctx := r.Context()
	v := tasksView{Page: s.pageData(r), Filter: f, Prompt: f.FromPrompt}
	var err error
	if v.Stamp, err = s.deps.Tasks.TaskStamp(ctx, f.Sight); err != nil {
		return v, fmt.Errorf("task stamp: %w", err)
	}
	v.Repos = s.withAgent(ctx, s.repoMenu(ctx))
	if v.Specs, err = s.specEntries(ctx, v.Repos.Seen); err != nil {
		return v, err
	}
	if f.Spec != "" {
		if v.Spec = selected(v.Specs, string(f.Spec)); v.Spec == nil {
			v.SpecName = string(f.Spec)
		}
	}
	v.List, err = s.listOf(r, f, layoutOf(r.URL.Query()))
	v.Repos.Tries = v.List.Fresh
	return v, err
}

// listFragment answers the refresh. The rows replace the list and the count rides along.
func (s *server) listFragment(w http.ResponseWriter, r *http.Request, f domain.TaskFilter) {
	list, err := s.listOf(r, f, layoutOf(r.URL.Query()))
	if err != nil {
		serverError(w, r, err)
		return
	}
	w.Header().Add("Vary", "HX-Request")
	render(w, r, http.StatusOK, listResponse(tasksView{Filter: f, List: list}))
}

func startersOf(items []domain.TaskListing) []domain.Person {
	out := make([]domain.Person, len(items))
	for i, it := range items {
		out[i] = it.Task.StartedBy
	}
	return out
}
