package storetest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// ListStore is a task store that also lists tasks for the portal and hands out task numbers.
type ListStore interface {
	Store
	ListTasks(ctx context.Context, f domain.TaskFilter) (domain.TaskList, error)
	// Starters lists the people who started tasks in the scope of f, by Spec and FromPrompt only.
	Starters(ctx context.Context, f domain.TaskFilter) ([]string, error)
	// TaskRepositories lists the repositories that had a task in the scope of f, by Spec, FromPrompt and Sight only.
	TaskRepositories(ctx context.Context, f domain.TaskFilter) ([]domain.Repo, error)
	NextTaskID(ctx context.Context) (domain.TaskID, error)
}

// RunList runs the listing cases on a fresh store each.
func RunList(t *testing.T, fresh func(t *testing.T) ListStore) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, ListStore)
	}{
		{"newest first, a tie broken by the number", listOrder},
		{"each filter", listFilters},
		{"filters together", listCombined},
		{"the produced filter and the newest page", listProduced},
		{"a limit says there are more", listLimit},
		{"a superseded task names its replacement", listReplacedBy},
		{"starters are the people in the scope", listStarters},
		{"task repositories are those in the scope, once each", listTaskRepositories},
		{"task numbers go up and are never repeated", listNumbers},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, fresh(t)) })
	}
}

type seed struct {
	id    domain.TaskID
	age   int64
	state domain.State
	by    domain.Person
	spec  string
	repo  string
	event bool
}

func (sd seed) task() domain.Task {
	repo := shop
	if sd.repo != "" {
		repo.Path = domain.RepoPath(sd.repo)
	}
	t := domain.Task{ID: sd.id, Repo: repo, Prompt: "p", StartedBy: sd.by, State: sd.state, LastSeq: 1, CreatedAt: at(sd.age)}
	if sd.spec != "" {
		t.Spec = &domain.Spec{Name: domain.SpecName(sd.spec), File: "tasks/" + sd.spec + ".yaml"}
	}
	if sd.event {
		t.Event = &domain.Event{Source: "forge", Group: "g", Rev: domain.Revision("r" + string(sd.id))}
	}
	return t
}

func seedAll(t *testing.T, s ListStore, seeds ...seed) {
	t.Helper()
	for _, sd := range seeds {
		create(t, Subject{Store: s}, sd.task())
	}
}

func listed(t *testing.T, s ListStore, f domain.TaskFilter) []string {
	t.Helper()
	got, err := s.ListTasks(context.Background(), f)
	if err != nil {
		t.Fatalf("list %+v: %v", f, err)
	}
	ids := make([]string, len(got.Items))
	for i, it := range got.Items {
		ids[i] = string(it.Task.ID)
	}
	return ids
}

func wantIDs(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func listOrder(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "9", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "10", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "2", age: 1, state: domain.Done, by: "Mia"},
		seed{id: "11", age: 9, state: domain.Waiting, by: "Ken"},
	)
	wantIDs(t, "all", listed(t, s, domain.TaskFilter{}), "11", "10", "9", "2")
}

func listFilters(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Waiting, by: "Mia"},
		seed{id: "2", age: 2, state: domain.Starting, by: "Ken", repo: "docs"},
		seed{id: "3", age: 3, state: domain.Running, by: "Mia"},
		seed{id: "4", age: 4, state: domain.Delivering, by: "Mia", spec: "PR evidence", event: true},
		seed{id: "5", age: 5, state: domain.Done, by: domain.EventStarterPrefix + "forge", spec: "PR evidence", event: true},
		seed{id: "6", age: 6, state: domain.Failed, by: "Ken", spec: "Dependency check", repo: "docs"},
		seed{id: "7", age: 7, state: domain.Cancelled, by: "Mia"},
		seed{id: "8", age: 8, state: domain.Superseded, by: domain.EventStarterPrefix + "forge", spec: "Dependency check", event: true},
	)
	for name, tc := range map[string]struct {
		f    domain.TaskFilter
		want []string
	}{
		"a spec":                   {domain.TaskFilter{Spec: "PR evidence"}, []string{"5", "4"}},
		"a spec nobody ran":        {domain.TaskFilter{Spec: "Nope"}, nil},
		"from a prompt":            {domain.TaskFilter{FromPrompt: true}, []string{"7", "3", "2", "1"}},
		"a repository":             {domain.TaskFilter{Repo: domain.Repo{Host: shop.Host, Path: "docs"}}, []string{"6", "2"}},
		"a person":                 {domain.TaskFilter{StartedBy: "Ken"}, []string{"6", "2"}},
		"a person's name is exact": {domain.TaskFilter{StartedBy: "ken"}, nil},
		"an event":                 {domain.TaskFilter{ByEvent: true}, []string{"8", "5"}},
		"queued":                   {domain.TaskFilter{Group: domain.GroupQueued}, []string{"1"}},
		"running holds three":      {domain.TaskFilter{Group: domain.GroupRunning}, []string{"4", "3", "2"}},
		"done":                     {domain.TaskFilter{Group: domain.GroupDone}, []string{"5"}},
		"failed":                   {domain.TaskFilter{Group: domain.GroupFailed}, []string{"6"}},
		"cancelled holds two":      {domain.TaskFilter{Group: domain.GroupCancelled}, []string{"8", "7"}},
	} {
		wantIDs(t, name, listed(t, s, tc.f), tc.want...)
	}
}

func listCombined(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done, by: "Mia"},
		seed{id: "2", age: 2, state: domain.Failed, by: "Mia"},
		seed{id: "3", age: 3, state: domain.Done, by: "Ken"},
		seed{id: "4", age: 4, state: domain.Done, by: "Mia", repo: "docs"},
	)
	f := domain.TaskFilter{StartedBy: "Mia", Group: domain.GroupDone, Repo: shop}
	wantIDs(t, "Mia, done, shop", listed(t, s, f), "1")
	f.Repo = domain.Repo{}
	wantIDs(t, "Mia, done", listed(t, s, f), "4", "1")
	f.FromPrompt = true
	f.Spec = "PR evidence"
	wantIDs(t, "from a prompt and a spec", listed(t, s, f))
}

func listProduced(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done},
		seed{id: "2", age: 2, state: domain.Done},
		seed{id: "3", age: 3, state: domain.Done},
		seed{id: "4", age: 4, state: domain.Done},
		seed{id: "5", age: 5, state: domain.Done},
		seed{id: "6", age: 6, state: domain.Done},
	)
	add := func(id domain.TaskID, kind domain.EventKind, data string) {
		t.Helper()
		task := load(t, Subject{Store: s}, id)
		task.LastSeq++
		row := domain.EventRow{Task: id, Seq: task.LastSeq, At: at(100 + task.LastSeq), Kind: kind, Data: []byte(data)}
		if _, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Events: []domain.EventRow{row}}); err != nil {
			t.Fatalf("add a %s row to %s: %v", kind, id, err)
		}
	}
	const pull = `{"kind":"pull_request","url":"https://github.com/o/r/pull/1"}`
	add("1", domain.KindOutput, pull)
	add("1", domain.KindPublished, `{"version":1,"line":"a","entry_url":"/p/1/"}`)
	add("1", domain.KindPublished, `{"version":2,"line":"b","entry_url":"/p/2/"}`)
	add("2", domain.KindOutput, `{"kind":"branch_push","url":"https://github.com/o/r/tree/x"}`)
	add("3", domain.KindDelivered, `{"target":"o/r#1","external_id":"9","url":"https://github.com/o/r/pull/1#issuecomment-9"}`)
	add("4", domain.KindDelivered, `{"target":"o/r#1","external_id":"9"}`)
	add("5", domain.KindPublished, `{"version":1,"line":"a","entry_url":"/p/1/"}`)

	wantIDs(t, "a pull request", listed(t, s, domain.TaskFilter{Produced: domain.OutputPullRequest}), "1")
	wantIDs(t, "a branch", listed(t, s, domain.TaskFilter{Produced: domain.OutputBranchPush}), "2")
	wantIDs(t, "a comment, which an answer with a link is", listed(t, s, domain.TaskFilter{Produced: domain.OutputComment}), "3")
	wantIDs(t, "an issue", listed(t, s, domain.TaskFilter{Produced: domain.OutputIssue}))
	wantIDs(t, "none, a result page and an answer with no link being none", listed(t, s, domain.TaskFilter{ProducedNone: true}), "6", "5", "4")
	wantIDs(t, "a pull request and a repository", listed(t, s, domain.TaskFilter{Produced: domain.OutputPullRequest, Repo: domain.Repo{Host: shop.Host, Path: "docs"}}))
	got, err := s.ListTasks(context.Background(), domain.TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[domain.TaskID]int{}
	for _, it := range got.Items {
		pages[it.Task.ID] = it.Page
	}
	if want := (map[domain.TaskID]int{"1": 2, "2": 0, "3": 0, "4": 0, "5": 1, "6": 0}); !maps.Equal(pages, want) {
		t.Errorf("newest pages = %v, want %v", pages, want)
	}
}

func listLimit(t *testing.T, s ListStore) {
	for i := range 5 {
		seedAll(t, s, seed{id: domain.TaskID(fmt.Sprint(i + 1)), age: int64(i), state: domain.Done, by: "Mia"})
	}
	got, err := s.ListTasks(context.Background(), domain.TaskFilter{Limit: 3})
	if err != nil || len(got.Items) != 3 || !got.More {
		t.Fatalf("limit 3 gave %d rows, more %v, %v", len(got.Items), got.More, err)
	}
	got, err = s.ListTasks(context.Background(), domain.TaskFilter{Limit: 5})
	if err != nil || len(got.Items) != 5 || got.More {
		t.Fatalf("limit 5 gave %d rows, more %v, %v", len(got.Items), got.More, err)
	}
}

func listReplacedBy(t *testing.T, s ListStore) {
	older, newer := seed{id: "1", age: 1, state: domain.Superseded, spec: "PR evidence", event: true}, seed{id: "2", age: 2, state: domain.Running, spec: "PR evidence", event: true}
	seedAll(t, s, older, newer, seed{id: "3", age: 3, state: domain.Superseded, by: "Mia"})
	got, err := s.ListTasks(context.Background(), domain.TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[domain.TaskID]domain.TaskID{}
	for _, it := range got.Items {
		byID[it.Task.ID] = it.ReplacedBy
	}
	if byID["1"] != "2" || byID["2"] != "" || byID["3"] != "" {
		t.Errorf("replaced by = %v, want task 1 replaced by 2 and nothing else", byID)
	}
}

func listStarters(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done, by: "Mia"},
		seed{id: "2", age: 2, state: domain.Done, by: "ken"},
		seed{id: "3", age: 3, state: domain.Done, by: "Mia", spec: "PR evidence", event: true},
		seed{id: "4", age: 4, state: domain.Done, by: domain.EventStarterPrefix + "forge", spec: "PR evidence", event: true},
		seed{id: "5", age: 5, state: domain.Done, by: "Ana", spec: "Dependency check"},
	)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		f    domain.TaskFilter
		want []string
	}{
		"all":                       {domain.TaskFilter{}, []string{"Ana", "ken", "Mia"}},
		"a spec":                    {domain.TaskFilter{Spec: "PR evidence"}, []string{"Mia"}},
		"from prompt":               {domain.TaskFilter{FromPrompt: true}, []string{"ken", "Mia"}},
		"ignores the other filters": {domain.TaskFilter{StartedBy: "Ana", Group: domain.GroupFailed}, []string{"Ana", "ken", "Mia"}},
	} {
		got, err := s.Starters(ctx, tc.f)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, %v, want %v", name, got, err, tc.want)
		}
	}
}

func listTaskRepositories(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done, by: "Mia", repo: "example-org/shop-web"},
		seed{id: "2", age: 2, state: domain.Done, by: "ken", repo: "example-org/shop-web"},
		seed{id: "3", age: 3, state: domain.Done, by: "Mia", repo: "example-org/Docs", spec: "PR evidence"},
		seed{id: "4", age: 4, state: domain.Done, by: "Ana", repo: "example-org/api"},
	)
	paths := func(rs []domain.Repo) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = string(r.Path)
		}
		return out
	}
	shopOnly := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: domain.Repo{Host: shop.Host, Path: "example-org/shop-web"}}}, FetchedAt: at(0)}, "forge", at(0))
	for name, tc := range map[string]struct {
		f    domain.TaskFilter
		want []string
	}{
		"all":         {domain.TaskFilter{}, []string{"example-org/api", "example-org/Docs", "example-org/shop-web"}},
		"a spec":      {domain.TaskFilter{Spec: "PR evidence"}, []string{"example-org/Docs"}},
		"from prompt": {domain.TaskFilter{FromPrompt: true}, []string{"example-org/api", "example-org/shop-web"}},
		"in sight":    {domain.TaskFilter{Sight: shopOnly}, []string{"example-org/shop-web"}},
	} {
		got, err := s.TaskRepositories(context.Background(), tc.f)
		if err != nil || !slices.Equal(paths(got), tc.want) {
			t.Errorf("%s: %v, %v, want %v", name, paths(got), err, tc.want)
		}
	}
}

func listNumbers(t *testing.T, s ListStore) {
	seen := map[domain.TaskID]bool{}
	var last domain.TaskID
	for range 5 {
		id, err := s.NextTaskID(context.Background())
		if err != nil || id == "" || seen[id] {
			t.Fatalf("number %q, %v, seen before: %v", id, err, seen[id])
		}
		if len(id) < len(last) || (len(id) == len(last) && id <= last) {
			t.Errorf("number %q does not follow %q", id, last)
		}
		seen[id], last = true, id
	}
}
