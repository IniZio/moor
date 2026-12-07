package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// listView is the part of the Tasks screen that the refresh replaces: the count and the rows. All is the number of
// tasks that match the filter, not the number of rows loaded.
type listView struct {
	Count string
	// Tabs says to show the All and For you tabs, with the number of tasks in each.
	Tabs     bool
	All, You int
	Rows     []rowView
	Empty    string
	// Older is the query that loads the page after the rows, and empty when none are left.
	Older string
	// Fresh is a list with no task in it and nothing to filter it by, so the page explains itself instead.
	Fresh bool
}

// tasksView is everything the Tasks screen draws. Spec is the selected spec when one is, and SpecName names the
// selection when the team's home has no such spec any more.
type tasksView struct {
	Page     page
	Specs    []specEntry
	Spec     *specEntry
	SpecName string
	Prompt   bool
	Repos    repoMenu
	Filter   domain.TaskFilter
	List     listView
	// Notify is the person's level for the selected spec, nil for any other view.
	Notify *notifyPick
	// Stamp is the state of the task table the page was drawn from, which the stream tells changes against.
	Stamp string
}

func (s *server) now() time.Time {
	if s.deps.Now != nil {
		return s.deps.Now()
	}
	return time.Now()
}

// olderQuery is the query that asks for the page after list under f's filters, which is what the Older tasks link and
// its htmx request both send, and empty when none are left. For you has no pages, so it is never in it.
func olderQuery(f domain.TaskFilter, list domain.TaskList) string {
	if !list.More {
		return ""
	}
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
	q.Set("before", list.Next.String())
	return q.Encode()
}

// youTab is what the For you tab holds: the tasks that hold something for the person, each with its reason, and how many
// of them are theirs and not only watched.
type youTab struct {
	items    []domain.TaskListing
	why      map[domain.TaskID]string
	personal int
}

func (s *server) youTabOf(ctx context.Context, f domain.TaskFilter) (youTab, error) {
	listed, you, err := s.forYouOf(ctx, f)
	tab := youTab{why: map[domain.TaskID]string{}}
	for _, y := range you {
		if y.Personal {
			tab.personal++
		}
		tab.why[y.Task.ID] = y.Why
		tab.items = append(tab.items, listed[slices.IndexFunc(listed, func(l domain.TaskListing) bool { return l.Task.ID == y.Task.ID })])
	}
	return tab, err
}

func (s *server) rowsOf(ctx context.Context, items []domain.TaskListing, why map[domain.TaskID]string) []rowView {
	rows := make([]rowView, len(items))
	n := s.namesOf(ctx, startersOf(items)...)
	for i, it := range items {
		rows[i] = s.rowFor(it, n)
		rows[i].Why = why[it.Task.ID]
	}
	s.markWaits(ctx, items, rows)
	s.markHeldRows(ctx, items, rows)
	return rows
}

func emptyText(f domain.TaskFilter) string {
	switch {
	case f.ForYou:
		return "Nothing for you. Asks to you, home changes for you and your ended tasks show here."
	case f.Text != "":
		return "No task matches the search."
	}
	return "No tasks yet."
}

func (s *server) listOf(r *http.Request, f domain.TaskFilter) (listView, error) {
	ctx := r.Context()
	v := listView{Empty: emptyText(f)}
	var you youTab
	page := f
	page.ForYou = false
	// The For you tab is read from the person's asks and tasks, never from the page loaded, so it is the same on every
	// page. A page after the first is rows only and counts no tab.
	if s.deps.Notify != nil && (f.ForYou || f.Before.IsZero()) {
		var err error
		if you, err = s.youTabOf(ctx, f); err != nil {
			return v, err
		}
		v.Tabs, v.You = true, you.personal
		if f.ForYou {
			page.Limit = 1
		}
	}
	list, err := s.deps.Tasks.ListTasks(ctx, page)
	if err != nil {
		return v, fmt.Errorf("list tasks: %w", err)
	}
	v.All, v.Count = list.Total, countText(list.Total)
	items := you.items
	if !f.ForYou {
		items, v.Older = list.Items, olderQuery(f, list)
	}
	v.Rows = s.rowsOf(ctx, items, you.why)
	v.Fresh = len(items) == 0 && unfiltered(f)
	return v, nil
}

// unfiltered tells whether f narrows nothing and starts at the newest.
func unfiltered(f domain.TaskFilter) bool {
	return f.Spec == "" && !f.FromPrompt && !f.ForYou && f.Text == "" && f.Before.IsZero()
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
	v.Repos = s.repoMenu(ctx)
	if v.Specs, err = s.specEntries(ctx, v.Repos.Seen); err != nil {
		return v, err
	}
	if f.Spec != "" {
		if v.Spec = selected(v.Specs, string(f.Spec)); v.Spec == nil {
			v.SpecName = string(f.Spec)
		}
	}
	if v.Spec != nil && v.Spec.Name != "" {
		v.Notify = s.pickFor(ctx, domain.SpecScope(domain.SpecName(v.Spec.Name)), v.Spec.Name)
	}
	v.List, err = s.listOf(r, f)
	v.Repos.Tries = v.List.Fresh
	return v, err
}

// listFragment answers the refresh. The rows replace the list and the count rides along.
func (s *server) listFragment(w http.ResponseWriter, r *http.Request, f domain.TaskFilter) {
	list, err := s.listOf(r, f)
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
