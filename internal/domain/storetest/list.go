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
	// TaskCounts counts the tasks of each repository in sight, and those of them that are live.
	TaskCounts(ctx context.Context, sight domain.Sight) ([]domain.RepoTaskCount, error)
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
		{"the text filter", listText},
		{"the newest page", listNewestPage},
		{"a limit says there are more", listLimit},
		{"pages by cursor over tasks that share a time", listCursorPages},
		{"a cursor page keeps the filters and the total", listCursorFilters},
		{"a superseded task names its replacement", listReplacedBy},
		{"task counts are per repository in sight, with the live ones", listTaskCounts},
		{"task numbers go up and are never repeated", listNumbers},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, fresh(t))
		})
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
	// prompt is the task's prompt, whose first line is its title when it has no spec.
	prompt string
}

func (sd seed) promptOrDefault() string {
	if sd.prompt != "" {
		return sd.prompt
	}
	return "p"
}

func (sd seed) task() domain.Task {
	repo := shop
	if sd.repo != "" {
		repo.Path = domain.RepoPath(sd.repo)
	}
	t := domain.Task{ID: sd.id, Repo: repo, Prompt: sd.promptOrDefault(), StartedBy: sd.by, State: sd.state, LastSeq: 1, CreatedAt: at(sd.age)}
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
		seed{id: "11", age: 9, state: domain.Queued, by: "Ken"},
	)
	wantIDs(t, "all", listed(t, s, domain.TaskFilter{}), "11", "10", "9", "2")
}

func listFilters(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Queued, by: "Mia"},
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
		"a person":                 {domain.TaskFilter{StartedBy: "Ken"}, []string{"6", "2"}},
		"a person's name is exact": {domain.TaskFilter{StartedBy: "ken"}, nil},
		"queued":                   {domain.TaskFilter{Group: domain.GroupQueued}, []string{"1"}},
		"running holds three":      {domain.TaskFilter{Group: domain.GroupRunning}, []string{"4", "3", "2"}},
		"done":                     {domain.TaskFilter{Group: domain.GroupDone}, []string{"5"}},
		"failed":                   {domain.TaskFilter{Group: domain.GroupFailed}, []string{"6"}},
		"cancelled holds two":      {domain.TaskFilter{Group: domain.GroupCancelled}, []string{"8", "7"}},
		"the newest of each spec":  {domain.TaskFilter{LatestOfSpec: true}, []string{"8", "5"}},
	} {
		wantIDs(t, name, listed(t, s, tc.f), tc.want...)
	}
}

func listText(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done, by: "Mia", prompt: "Fix the Checkout test\nand more"},
		seed{id: "2", age: 2, state: domain.Done, by: "Ken", repo: "docs", prompt: "Refresh screenshots"},
		seed{id: "3", age: 3, state: domain.Done, by: "Mia", spec: "PR evidence", event: true, prompt: "Show evidence for the checkout"},
	)
	for name, tc := range map[string]struct {
		f    domain.TaskFilter
		want []string
	}{
		"a title word in any case":            {domain.TaskFilter{Text: "CHECKOUT"}, []string{"1"}},
		"a saved task's name is its title":    {domain.TaskFilter{Text: "evidence"}, []string{"3"}},
		"only the first line of a prompt":     {domain.TaskFilter{Text: "and more"}, nil},
		"a repository":                        {domain.TaskFilter{Text: "docs"}, []string{"2"}},
		"a repository with its host":          {domain.TaskFilter{Text: "forge.example/acme/shop"}, []string{"3", "1"}},
		"a person in any case":                {domain.TaskFilter{Text: "KEN"}, []string{"2"}},
		"nothing matches":                     {domain.TaskFilter{Text: "zebra"}, nil},
		"a wildcard is plain text":            {domain.TaskFilter{Text: "%"}, nil},
		"text with the scope of a saved task": {domain.TaskFilter{Text: "shop", Spec: "PR evidence"}, []string{"3"}},
	} {
		wantIDs(t, name, listed(t, s, tc.f), tc.want...)
	}
}

// seedNewestPages gives tasks 1 to 6 the rows listNewestPage reads: pull requests, branch pushes, answers and result pages.
// Task 6 publishes its report, then the check table its saved task declares, whose row holds the counts.
func seedNewestPages(t *testing.T, s ListStore) {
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
	add("1", domain.KindPublished, `{"version":1,"line":"a","entry_url":"/p/1/","raised":"1 Blocked"}`)
	add("1", domain.KindPublished, `{"version":2,"line":"b","entry_url":"/p/2/","raised":"2 Looks off","counts":"1 Fail · 2 Pass","worst":"fail"}`)
	add("2", domain.KindOutput, `{"kind":"branch_push","url":"https://github.com/o/r/tree/x"}`)
	add("3", domain.KindDelivered, `{"target":"o/r#1","external_id":"9","url":"https://github.com/o/r/pull/1#issuecomment-9"}`)
	add("4", domain.KindDelivered, `{"target":"o/r#1","external_id":"9"}`)
	add("5", domain.KindPublished, `{"version":1,"line":"a","entry_url":"/p/1/"}`)
	add("6", domain.KindPublished, `{"version":1,"output":"report","line":"report","entry_url":"/p/1/"}`)
	add("6", domain.KindPublished, `{"version":2,"output":"cases","rev":1,"line":"cases","entry_url":"/p/2/","raised":"1 Looks off · 1 Blocked","counts":"1 Blocked · 1 Looks off · 2 Pass","worst":"blocked"}`)
}

func listNewestPage(t *testing.T, s ListStore) {
	seedNewestPages(t, s)
	got, err := s.ListTasks(context.Background(), domain.TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[domain.TaskID]int{}
	raised := map[domain.TaskID]string{}
	gists := map[domain.TaskID]domain.ResultGist{}
	for _, it := range got.Items {
		pages[it.Task.ID] = it.Page
		gists[it.Task.ID] = it.Result
		if it.Raised != "" {
			raised[it.Task.ID] = it.Raised
		}
	}
	if want := (map[domain.TaskID]string{"1": "2 Looks off", "6": "1 Looks off · 1 Blocked"}); !maps.Equal(raised, want) {
		t.Errorf("counts lines = %v, want %v", raised, want)
	}
	if want := (map[domain.TaskID]int{"1": 2, "2": 0, "3": 0, "4": 0, "5": 1, "6": 1}); !maps.Equal(pages, want) {
		t.Errorf("newest pages = %v, want %v", pages, want)
	}
	for id, want := range map[domain.TaskID]domain.ResultGist{
		"1": {Line: "b", Counts: "1 Fail · 2 Pass", Worst: domain.OutcomeFail},
		"6": {Line: "report", Counts: "1 Blocked · 1 Looks off · 2 Pass", Worst: domain.OutcomeBlocked},
	} {
		if gists[id] != want {
			t.Errorf("task %s gist = %+v, want %+v", id, gists[id], want)
		}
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

// walk reads every page of f, limit tasks at a time, and returns the ids in the order they came. between runs after each page that has another.
func walk(t *testing.T, s ListStore, f domain.TaskFilter, limit int, between func()) []string {
	t.Helper()
	var ids []string
	f.Limit = limit
	for page := 0; page < 20; page++ {
		got, err := s.ListTasks(context.Background(), f)
		if err != nil {
			t.Fatalf("page %d of %+v: %v", page, f, err)
		}
		for _, it := range got.Items {
			ids = append(ids, string(it.Task.ID))
		}
		if !checkNext(t, got, limit) {
			return ids
		}
		f.Before = got.Next
		if between != nil {
			between()
		}
	}
	t.Fatal("more than 20 pages: the cursor does not advance")
	return nil
}

// checkNext says whether another page follows got, after checking that its cursor is the key of its last task, and that
// the last page has none.
func checkNext(t *testing.T, got domain.TaskList, limit int) bool {
	t.Helper()
	if !got.More {
		if !got.Next.IsZero() {
			t.Errorf("the last page names a next cursor %v", got.Next)
		}
		return false
	}
	if len(got.Items) != limit || got.Next.IsZero() || got.Next.ID != got.Items[limit-1].Task.ID {
		t.Fatalf("a page of %d items has next %+v, want %d items and the last one's key", len(got.Items), got.Next, limit)
	}
	return true
}

// Three of the tasks share one time and their numbers differ in length, as the order breaks such a tie by length and then text.
func listCursorPages(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "9", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "10", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "100", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "2", age: 5, state: domain.Done, by: "Mia"},
		seed{id: "3", age: 1, state: domain.Done, by: "Mia"},
		seed{id: "4", age: 9, state: domain.Done, by: "Mia"},
		seed{id: "5", age: 9, state: domain.Done, by: "Ken"},
	)
	whole := listed(t, s, domain.TaskFilter{})
	wantIDs(t, "the unpaged order", whole, "5", "4", "100", "10", "9", "2", "3")
	for _, size := range []int{1, 2, 3, 4} {
		wantIDs(t, fmt.Sprintf("pages of %d", size), walk(t, s, domain.TaskFilter{}, size, nil), whole...)
	}
	// A task that starts while someone scrolls is newest, so the pages after the first neither repeat a row nor skip one.
	started := false
	got := walk(t, s, domain.TaskFilter{}, 3, func() {
		if !started {
			started = true
			seedAll(t, s, seed{id: "11", age: 20, state: domain.Queued, by: "Ana"})
		}
	})
	wantIDs(t, "pages with a task started between them", got, whole...)
	wantIDs(t, "the first page afterwards", listed(t, s, domain.TaskFilter{Limit: 2}), "11", "5")
}

func listCursorFilters(t *testing.T, s ListStore) {
	var seeds []seed
	for i := range 9 {
		by, state := domain.Person("Mia"), domain.Done
		if i%3 == 0 {
			by, state = "Ken", domain.Failed
		}
		seeds = append(seeds, seed{id: domain.TaskID(fmt.Sprint(i + 1)), age: int64(i / 2), state: state, by: by, prompt: fmt.Sprintf("Fix item %d", i+1)})
	}
	seedAll(t, s, seeds...)
	for name, tc := range map[string]struct {
		f    domain.TaskFilter
		want []string
	}{
		"a person":         {domain.TaskFilter{StartedBy: "Ken"}, []string{"7", "4", "1"}},
		"a state group":    {domain.TaskFilter{Group: domain.GroupFailed}, []string{"7", "4", "1"}},
		"a word of a task": {domain.TaskFilter{Text: "item 5"}, []string{"5"}},
		"everything":       {domain.TaskFilter{}, []string{"9", "8", "7", "6", "5", "4", "3", "2", "1"}},
	} {
		wantIDs(t, name+", paged by two", walk(t, s, tc.f, 2, nil), tc.want...)
		first, err := s.ListTasks(context.Background(), domain.TaskFilter{StartedBy: tc.f.StartedBy, Group: tc.f.Group, Text: tc.f.Text, Limit: 1})
		if err != nil || first.Total != len(tc.want) {
			t.Errorf("%s: total %d, want %d, %v", name, first.Total, len(tc.want), err)
		}
	}
	// The total counts what matches, past the cursor too.
	later, err := s.ListTasks(context.Background(), domain.TaskFilter{Limit: 2, Before: domain.TaskCursor{At: at(2), ID: "5"}})
	if err != nil || later.Total != 9 {
		t.Errorf("total after a cursor = %d, want 9, %v", later.Total, err)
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

func listTaskCounts(t *testing.T, s ListStore) {
	seedAll(t, s,
		seed{id: "1", age: 1, state: domain.Done, by: "Mia", repo: "example-org/shop-web"},
		seed{id: "2", age: 2, state: domain.Running, by: "ken", repo: "example-org/shop-web"},
		seed{id: "3", age: 3, state: domain.Queued, by: "Mia", repo: "example-org/Docs", spec: "PR evidence"},
		seed{id: "4", age: 4, state: domain.Cancelled, by: "Ana", repo: "example-org/api"},
	)
	line := func(cs []domain.RepoTaskCount) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = fmt.Sprintf("%s %d/%d", c.Repo.Path, c.Live, c.Total)
		}
		return out
	}
	shopOnly := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: domain.Repo{Host: shop.Host, Path: "example-org/shop-web"}}}, FetchedAt: at(0)}, "forge", at(0))
	for name, tc := range map[string]struct {
		sight domain.Sight
		want  []string
	}{
		"all":      {domain.Sight{}, []string{"example-org/api 0/1", "example-org/Docs 1/1", "example-org/shop-web 1/2"}},
		"in sight": {shopOnly, []string{"example-org/shop-web 1/2"}},
	} {
		got, err := s.TaskCounts(context.Background(), tc.sight)
		if err != nil || !slices.Equal(line(got), tc.want) {
			t.Errorf("%s: %v, %v, want %v", name, line(got), err, tc.want)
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
