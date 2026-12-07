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
// its htmx request both send, and empty when none are left.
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

// youTab is what the for-you list holds: the tasks that hold something for the person, each with its reason.
type youTab struct {
	items []domain.TaskListing
	why   map[domain.TaskID]string
}

func (s *server) youTabOf(ctx context.Context, f domain.TaskFilter) (youTab, error) {
	listed, you, err := s.forYouOf(ctx, f)
	tab := youTab{why: map[domain.TaskID]string{}}
	for _, y := range you {
		tab.why[y.Task.ID] = y.Why
		tab.items = append(tab.items, listed[slices.IndexFunc(listed, func(l domain.TaskListing) bool { return l.Task.ID == y.Task.ID })])
	}
	return tab, err
}

func (s *server) listOf(r *http.Request, f domain.TaskFilter) (listView, error) {
	ctx := r.Context()
	list, err := s.deps.Tasks.ListTasks(ctx, f)
	if err != nil {
		return listView{}, fmt.Errorf("list tasks: %w", err)
	}
	v := listView{Count: countText(list.Total), Older: olderQuery(f, list), Rows: make([]rowView, len(list.Items))}
	n := s.namesOf(ctx, startersOf(list.Items)...)
	for i, it := range list.Items {
		v.Rows[i] = s.rowFor(it, n)
	}
	s.markWaits(ctx, list.Items, v.Rows)
	s.markHeldRows(ctx, list.Items, v.Rows)
	v.Empty = "No tasks yet."
	if f.Text != "" {
		v.Empty = "No task matches the search."
	}
	v.Fresh = len(list.Items) == 0 && unfiltered(f)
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
