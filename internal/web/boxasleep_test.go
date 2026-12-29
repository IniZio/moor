package web

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheBoxLineOfAnAsleepBoxSaysEverythingInItIsKept(t *testing.T) {
	asleep := boxReady(lazyUp()).state(sec(200), domain.Running, domain.Done, "published").box(sec(201), domain.BoxAsleep, "24 MiB in memory, 333 MiB in swap")
	v := buildRun(taskIn("145", domain.Done), asleep.rows, start.Add(min2(5, 0)))
	steps := mainSteps(v)
	if len(steps) == 0 || steps[0].Name != "Box asleep: everything in it is kept" || steps[0].Mark != domain.GroupQueued {
		t.Fatalf("Box rows %+v, want the asleep line marked as waiting", steps)
	}
	if !slices.Contains(steps[0].Log, "24 MiB in memory, 333 MiB in swap") {
		t.Errorf("the asleep line's log %q does not say what the Box holds", steps[0].Log)
	}
}

func TestTheBoxAndScreenTabsSayABoxIsAsleep(t *testing.T) {
	b := domain.NamedBox{Name: domain.MainBox, State: domain.BoxAsleep}
	if got := boxSentence(b, true); got != "Box main is asleep. A reply in its thread wakes it." {
		t.Errorf("the Box well says %q", got)
	}
	if boxShellStates[domain.BoxAsleep].word != "asleep" || boxGlyph(b) != "pause" {
		t.Errorf("the Box strip says %q with glyph %q", boxShellStates[domain.BoxAsleep].word, boxGlyph(b))
	}
}

func TestTheContainersLineOfADoneTaskWhoseBoxSleeps(t *testing.T) {
	ended := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	done := domain.Task{State: domain.Done, EndedAt: ended, KeepUntil: ended.Add(24 * time.Hour)}
	want := "Box asleep with everything in it kept. A message wakes it. Containers kept until Nov 30, 09:00 for follow-up."
	if got := containersLine(done, false, ended.Add(time.Hour), domain.BoxAsleep); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestTheExecToolsSendAnAsleepBoxToBoxStart(t *testing.T) {
	b, srv := execPortal(t, wire.BoxExecResult{Ended: true})
	b.boxes = append(b.boxes, domain.NamedBox{Name: "api", State: domain.BoxAsleep})
	text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "api", "command": "true"})
	if want := "Box api is asleep; box_start wakes it as it was\n"; !isErr || text != want {
		t.Errorf("error %v, text %q, want %q", isErr, text, want)
	}
	if strings.Contains(text, "stopped") {
		t.Errorf("an asleep Box reads as stopped: %q", text)
	}
}
