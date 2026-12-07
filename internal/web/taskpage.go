package web

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// listView is the part of the Tasks screen that the refresh replaces: the count and the rows.
type listView struct {
	Count string
	// Tabs says to show the All and For you tabs, with the number of tasks in each.
	Tabs     bool
	All, You int
	Rows     []rowView
	Empty    string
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

// markForYou counts the tabs, and when only is set keeps the rows of the items, newest first, each with its reason.
func (v *listView) markForYou(items []domain.ForYouItem, listed []domain.TaskListing, only bool) {
	v.Tabs, v.All = true, len(listed)
	var rows []rowView
	for _, it := range items {
		if it.Personal {
			v.You++
		}
		if i := slices.IndexFunc(listed, func(l domain.TaskListing) bool { return l.Task.ID == it.Task.ID }); i >= 0 {
			row := v.Rows[i]
			row.Why = it.Why
			rows = append(rows, row)
		}
	}
	if only {
		v.Rows, v.Empty = rows, "Nothing for you. Asks to you, home changes for you and your ended tasks show here."
	}
}

func (s *server) listOf(r *http.Request, f domain.TaskFilter) (listView, error) {
	list, err := s.deps.Tasks.ListTasks(r.Context(), f)
	if err != nil {
		return listView{}, fmt.Errorf("list tasks: %w", err)
	}
	v := listView{Count: countText(len(list.Items), list.More), Rows: make([]rowView, len(list.Items))}
	n := s.namesOf(r.Context(), startersOf(list.Items)...)
	for i, it := range list.Items {
		v.Rows[i] = s.rowFor(it, n)
	}
	s.markWaits(r.Context(), list.Items, v.Rows)
	s.markHeldRows(r.Context(), list.Items, v.Rows)
	v.Empty = "No tasks yet."
	if f.Text != "" {
		v.Empty = "No task matches the search."
	}
	v.Fresh = len(list.Items) == 0 && f.Spec == "" && !f.FromPrompt && !f.ForYou && f.Text == ""
	if s.deps.Notify != nil {
		v.markForYou(s.forYou(r.Context(), list.Items), list.Items, f.ForYou)
	}
	return v, nil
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
	f, err := parseFilter(r.Context(), r.URL.Query())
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
