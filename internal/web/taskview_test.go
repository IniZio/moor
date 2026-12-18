package web

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var noon = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func TestAgeIsWordedInTheLargestWholeUnit(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Minute: "just now", 0: "just now", 59 * time.Second: "just now", time.Minute: "1m ago", 12*time.Minute + 40*time.Second: "12m ago",
		59 * time.Minute: "59m ago", time.Hour: "1h ago", 23*time.Hour + 59*time.Minute: "23h ago", 24 * time.Hour: "1d ago", 4*24*time.Hour + 5*time.Hour: "4d ago",
	} {
		if got := ago(noon, noon.Add(-d)); got != want {
			t.Errorf("%v ago = %q, want %q", d, got, want)
		}
	}
}

func TestDurationIsWordedLikeTheMock(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 40 * time.Second: "40s", 62 * time.Second: "1m 02s", 9*time.Minute + 41*time.Second: "9m 41s", time.Hour + 5*time.Minute: "1h 05m",
		26 * time.Hour: "1d 02h", 59*time.Second + 600*time.Millisecond: "1m 00s",
	} {
		if got := lasted(noon, noon.Add(d)); got != want {
			t.Errorf("%v = %q, want %q", d, got, want)
		}
	}
	if got := lasted(noon, noon.Add(-time.Hour)); got != "0s" {
		t.Errorf("a task that ends before it starts lasted %q", got)
	}
}

func TestACountIsTheNumberOfTasks(t *testing.T) {
	for _, c := range []struct {
		n    int
		want string
	}{{0, "0 tasks"}, {1, "1 task"}, {10, "10 tasks"}, {200, "200 tasks"}} {
		if got := countText(c.n); got != c.want {
			t.Errorf("%d = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestARowNamesWhoStartedTheTaskWithoutItsNumber(t *testing.T) {
	spec := &domain.Spec{Name: "PR evidence", File: "tasks/pr-evidence.yaml"}
	for name, c := range map[string]struct {
		it   domain.TaskListing
		spec string
		who  string
	}{
		"a person":           {domain.TaskListing{Task: domain.Task{ID: "145", StartedBy: "Mia", Prompt: "Add a coupon\nmore"}}, "", "Mia"},
		"an event":           {domain.TaskListing{Task: domain.Task{ID: "142", Spec: spec, StartedBy: "event:github"}}, "PR evidence", "github event"},
		"Run by hand":        {domain.TaskListing{Task: domain.Task{ID: "134", Spec: spec, StartedBy: "Ken"}}, "PR evidence", "Ken"},
		"a draft tried":      {domain.TaskListing{Task: domain.Task{ID: "146", Spec: spec, StartedBy: "Mia", DraftOf: "PR evidence"}}, "PR evidence", "Mia"},
		"a superseded event": {domain.TaskListing{Task: domain.Task{ID: "141", Spec: spec, StartedBy: "event:github"}, ReplacedBy: "142"}, "PR evidence", "github event"},
	} {
		got := rowOf(c.it, noon, nil)
		if got.Spec != c.spec || got.Who != c.who {
			t.Errorf("%s: spec %q who %q, want %q %q", name, got.Spec, got.Who, c.spec, c.who)
		}
	}
}

// A repository's head counts who needs the viewer and what works, then every task; a waiting or queued task counts in
// the total alone, and a part whose count is zero is left out.
func TestARepositoryHeadCountsNeedsYouAndWorkingThenTheTotal(t *testing.T) {
	asked := rowView{Group: domain.GroupRunning, Asking: true, Asked: true}
	blocked := rowView{Group: groupWaiting, Wait: waitShort[domain.WaitPerson]}
	cases := []struct {
		name string
		rows []rowView
		want string
	}{
		{"all three", []rowView{asked, blocked, {Group: domain.GroupRunning}, {Group: domain.GroupDone}}, "2 need you · 1 working · 4 tasks"},
		{"one needs you", []rowView{asked, {Group: domain.GroupDone}}, "1 needs you · 2 tasks"},
		{"waiting only in the total", []rowView{
			{Group: domain.GroupRunning, Asking: true},
			{Group: groupWaiting, Wait: waitShort[domain.WaitModelLimit]},
			{Group: domain.GroupQueued, Wait: waitShort[domain.WaitNoMachine]},
			{Group: domain.GroupCancelled},
		}, "4 tasks"},
		{"one task", []rowView{{Group: domain.GroupFailed}}, "1 task"},
	}
	for _, c := range cases {
		if got := groupNote(c.rows, layoutRepo); got != c.want {
			t.Errorf("%s: the head says %q, want %q", c.name, got, c.want)
		}
	}
}
