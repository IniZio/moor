package web

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func (f fakeTasks) ListTasks(_ context.Context, fl domain.TaskFilter) (domain.TaskList, error) {
	var out domain.TaskList
	all := f.g.mem.Tasks()
	slices.Reverse(all)
	for _, t := range all {
		if fl.Sight.Sees(t.Repo) && (fl.Group == "" || t.State.Group() == fl.Group) {
			out.Items = append(out.Items, domain.TaskListing{Task: t})
		}
	}
	// A page starts after the cursor's task and holds Limit tasks, as the store's does.
	if !fl.Before.IsZero() {
		out.Items = out.Items[slices.IndexFunc(out.Items, func(l domain.TaskListing) bool { return l.Task.ID == fl.Before.ID })+1:]
	}
	if fl.Limit > 0 && len(out.Items) > fl.Limit {
		out.Items, out.More = out.Items[:fl.Limit], true
		last := out.Items[fl.Limit-1].Task
		out.Next = domain.TaskCursor{At: last.CreatedAt, ID: last.ID}
	}
	return out, nil
}

func (g *personRig) taskList(t *testing.T, srv *httptest.Server, args map[string]any) string {
	t.Helper()
	text, isErr := asPerson(t, srv, "mia.session", "task_list", args)
	if isErr {
		t.Fatalf("task_list %v: %s", args, text)
	}
	return text
}

func between(s, from, to string) string {
	_, rest, _ := strings.Cut(s, from)
	text, _, _ := strings.Cut(rest, to)
	return text
}

func TestTheTaskListPagesByTheCursorTheLastPageGave(t *testing.T) {
	g := newPersonRig()
	for _, id := range []domain.TaskID{"11", "12", "13", "14", "15"} {
		g.preload(t, id, shopWeb, "github.com/mia")
	}
	srv := g.replica(t, fakeServices{})
	line := func(id string) string { return id + "\tqueued\texample-org/shop-web\tLook around\n" }
	more := func(cursor string) string {
		return "and more tasks: list again with a larger limit, or for the next ones with before=" + cursor + "\n"
	}
	first := g.taskList(t, srv, map[string]any{"limit": 2})
	cursor := between(first, "before=", "\n")
	if first != line("15")+line("14")+more(cursor) || cursor == "" {
		t.Fatalf("first page = %q", first)
	}
	second := g.taskList(t, srv, map[string]any{"limit": 2, "before": cursor})
	cursor = between(second, "before=", "\n")
	if second != line("13")+line("12")+more(cursor) {
		t.Fatalf("second page = %q", second)
	}
	if last := g.taskList(t, srv, map[string]any{"limit": 2, "before": cursor}); last != line("11") {
		t.Errorf("last page = %q, want task 11 alone with no more line", last)
	}
}

func TestTheTaskListRefusesACursorOrALimitThatIsNone(t *testing.T) {
	srv := newPersonRig().replica(t, fakeServices{})
	for arg, args := range map[string]map[string]any{"before": {"before": "garbage"}, "limit": {"limit": 5000}} {
		if text, isErr := asPerson(t, srv, "mia.session", "task_list", args); !isErr || !strings.Contains(text, arg) {
			t.Errorf("%s: error %v, %q", arg, isErr, text)
		}
	}
}

func TestTheTaskListGivesThirtyTasksWhenNoLimitIsPassed(t *testing.T) {
	g := newPersonRig()
	for i := range 31 {
		g.preload(t, domain.TaskID(itoa(int64(100+i))), shopWeb, "github.com/mia")
	}
	text := g.taskList(t, g.replica(t, fakeServices{}), nil)
	if n := strings.Count(text, "\tqueued\t"); n != 30 || !strings.Contains(text, "and more tasks: list again with a larger limit") {
		t.Errorf("%d tasks in %q, want 30 and how to get more", n, text)
	}
}
