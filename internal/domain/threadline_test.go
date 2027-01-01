package domain

import (
	"embed"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"
)

//go:embed *.go
var sources embed.FS

// awaitsDeclared is every wait the package declares as a constant of type Awaits, read from its source so a wait added
// later is walked without anyone listing it.
func awaitsDeclared(t *testing.T) []Awaits {
	t.Helper()
	entries, err := sources.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var out []Awaits
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := sources.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), e.Name(), src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			out = append(out, awaitsOf(n)...)
			return true
		})
	}
	return out
}

// awaitsOf is the waits a constant spec declares, none for any other node.
func awaitsOf(n ast.Node) []Awaits {
	spec, ok := n.(*ast.ValueSpec)
	if !ok {
		return nil
	}
	if id, typed := spec.Type.(*ast.Ident); !typed || id.Name != "Awaits" {
		return nil
	}
	var out []Awaits
	for _, v := range spec.Values {
		if lit, isLit := v.(*ast.BasicLit); isLit {
			s, _ := strconv.Unquote(lit.Value)
			out = append(out, Awaits(s))
		}
	}
	return out
}

// everyPlace is a task in each state, and in each wait of a waiting one.
func everyPlace(waits []Awaits) []Task {
	var out []Task
	for state := range stateNames {
		if state != Waiting {
			out = append(out, Task{State: state})
		}
	}
	for _, a := range waits {
		out = append(out, Task{State: Waiting, Awaits: a})
	}
	return out
}

func TestEveryStateAndEveryWaitHasWordsInTheThreadLine(t *testing.T) {
	t.Parallel()
	waits := awaitsDeclared(t)
	if len(waits) < 8 {
		t.Fatalf("found %d waits in the source, want every constant of type Awaits", len(waits))
	}
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	for _, task := range everyPlace(waits) {
		for _, f := range []ThreadFacts{{Now: now}, {Now: now, Limited: true, LimitUntil: now.Add(time.Hour)}} {
			if got := ThreadLine(task, f); got == "" {
				t.Errorf("state %s, wait %q, facts %+v: an empty line, want words", task.State, task.Awaits, f)
			}
		}
	}
}

// A thread whose idle wait ran out is not finished: its session is quiet, and a message wakes it. Only a person's end reads
// done.
func TestAThreadPastItsIdleEndReadsQuietNotDone(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		task Task
		want string
	}{
		{"idle end", Task{State: Done, InThread: true, Deadline: at, EndedAt: at}, "Quiet"},
		{"ended by a person while idle", Task{State: Done, InThread: true, Deadline: at, EndedAt: at.Add(-time.Hour)}, "done"},
		{"ended by a person while it ran", Task{State: Done, InThread: true, EndedAt: at}, "done"},
		{"a task outside a thread", Task{State: Done, Deadline: at, EndedAt: at}, "done"},
	}
	for _, c := range cases {
		if got := ThreadLine(c.task, ThreadFacts{}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEveryRowOfTheThreadLineTableHasWords(t *testing.T) {
	t.Parallel()
	for row, say := range lineWords {
		if say(ThreadFacts{}) == "" {
			t.Errorf("row %d says nothing", row)
		}
	}
}

func TestTheThreadLineSaysWhyNothingIsHappening(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		task Task
		f    ThreadFacts
		want string
	}{
		{"queued", Task{State: Queued}, ThreadFacts{}, "Waiting for a free host slot"},
		{"idle", Task{State: Waiting, Awaits: AwaitsIdle}, ThreadFacts{}, "Idle: mention @moor here to continue"},
		{"idle with its slot given up", Task{State: Waiting, Awaits: AwaitsIdleParked}, ThreadFacts{Stopped: true}, "Idle: its Boxes are stopped, and a mention of @moor here starts them again"},
		{"asked", Task{State: Waiting}, ThreadFacts{}, "Needs you"},
		{"asked and parked", Task{State: Waiting, Awaits: AwaitsParked}, ThreadFacts{Stopped: true}, "Needs you. Its Boxes are stopped, and answering it, with its button or a mention of @moor here, starts them again"},
		{
			"limit reset today",
			Task{State: Running},
			ThreadFacts{Now: now, Limited: true, LimitUntil: now.Add(90 * time.Minute)},
			"The agent reached its usage limit until 10:30 UTC. Mention @moor here after that time to continue",
		},
		{
			"limit reset tomorrow",
			Task{State: Running},
			ThreadFacts{Now: now, Limited: true, LimitUntil: now.Add(24 * time.Hour)},
			"The agent reached its usage limit until 29 Dec 09:00 UTC. Mention @moor here after that time to continue",
		},
		{"limit with no time", Task{State: Running}, ThreadFacts{Now: now, Limited: true}, "The agent reached its usage limit. Mention @moor here once it resets to continue"},
		{"a limit does not hide a task that waits for a person", Task{State: Waiting}, ThreadFacts{Now: now, Limited: true}, "Needs you"},
		{"running", Task{State: Running}, ThreadFacts{}, "Running"},
		{"cancelled", Task{State: Cancelled}, ThreadFacts{}, "stopped"},
	}
	for _, c := range cases {
		if got := ThreadLine(c.task, c.f); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A thread's status line is shown in Slack, where moor reads only a message that mentions the bot, so no line of an idle,
// cut or limited task tells a person to reply: it says to mention the bot.
func TestNoThreadLineOfAWaitingTaskSaysToReply(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	facts := []ThreadFacts{{}, {Stopped: true}, {Now: now, Limited: true}, {Now: now, Limited: true, LimitUntil: now.Add(time.Hour)}}
	for row, say := range lineWords {
		for _, f := range facts {
			if got := say(f); strings.Contains(strings.ToLower(got), "reply") {
				t.Errorf("row %d says %q, want a mention of the bot in place of a reply", row, got)
			}
		}
	}
}
