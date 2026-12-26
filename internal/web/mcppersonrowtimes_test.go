package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// timedRig is a personRig whose clock the test moves, started at a wall time in Hong Kong so that a row's time shows
// whether it is told in UTC.
func timedRig() (*personRig, *tasktest.Clock) {
	hk := time.Date(2026, 12, 5, 17, 0, 0, 0, time.FixedZone("HKT", 8*3600))
	clock := tasktest.NewClock(hk)
	mem := tasktest.NewMemory()
	return &personRig{
		mem: mem, svc: task.New(mem, clock, task.Config{}), numbers: 40, versions: map[domain.TaskID][]domain.ResultVersion{},
		asks: &questions{}, kb: &keyboard{}, tune: func(*Config, *Deps) {},
	}, clock
}

// rowLine is the line of text that tells row seq of the task.
func rowLine(t *testing.T, text string, seq int64) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "row "+itoa(seq)+"\t") {
			return line
		}
	}
	t.Fatalf("no row %d in %q", seq, text)
	return ""
}

func TestTaskReadAndTaskWaitStartEachRowWithItsTimeInUTC(t *testing.T) {
	g, clock := timedRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	clock.Advance(83 * time.Second)
	g.say(t, "11", domain.RoleAgent, "first")
	clock.Advance(14*time.Hour + 2*time.Minute + 3*time.Second)
	g.say(t, "11", domain.RoleAgent, "second")
	g.setState("11", domain.Done)
	srv := g.toolPortal(t, nil)
	rows := g.mem.Events("11")
	first, second := rows[len(rows)-2].Seq, rows[len(rows)-1].Seq

	for _, tool := range []string{"task_read", "task_wait"} {
		text, isErr := asPerson(t, srv, "mia.session", tool, map[string]any{"task": "11"})
		if isErr {
			t.Fatalf("%s: error %q", tool, text)
		}
		for seq, want := range map[int64]string{
			first:  "12-05 09:01:23\trow " + itoa(first) + "\tmessage\tagent",
			second: "12-05 23:03:26\trow " + itoa(second) + "\tmessage\tagent",
		} {
			if got := rowLine(t, text, seq); got != want {
				t.Errorf("%s: row %d reads %q, want %q", tool, seq, got, want)
			}
		}
		textHas(t, tool, text, "last row: "+itoa(second)+"\n")
	}

	after, _ := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11", "after": first})
	if strings.Contains(after, "> first") || !strings.Contains(after, "12-05 23:03:26\trow "+itoa(second)+"\tmessage\tagent\n> second\n") {
		t.Errorf("after=%d: %q, want only the second row, with its time", first, after)
	}
}

func TestTaskReadAndTaskWaitSayTheirTimesAreUTC(t *testing.T) {
	g, _ := timedRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	srv := g.toolPortal(t, nil)
	list, err := agent(t, srv, "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tool := range list.Tools {
		if tool.Name == "task_read" || tool.Name == "task_wait" {
			seen[tool.Name] = true
			if !strings.Contains(tool.Description, "UTC") {
				t.Errorf("%s says %q, want it to say the row times are UTC", tool.Name, tool.Description)
			}
		}
	}
	if len(seen) != 2 {
		t.Errorf("found the tools %v, want task_read and task_wait", seen)
	}
}
