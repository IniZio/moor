package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheQuietLineUnderTheTitleHoldsWhoWhenHowLongTheAgentAndTheCheckout(t *testing.T) {
	rows := (&script{id: "145"}).setUp().rows
	task := taskIn("145", domain.Running)
	task.Harness = "claude"
	v := buildRun(task, rows, start.Add(min2(3, 48)+sec(31)))
	if got, want := quietFacts(v), " · Mia · 4m ago · 4m 19s · claude · main at 5f0e2b1"; got != want {
		t.Errorf("quiet line = %q, want %q", got, want)
	}
}

func TestAPageOpensOnTheTabThatShowsWhatTheTaskIsDoingOrProduced(t *testing.T) {
	rows := (&script{id: "145"}).setUp().rows
	running := buildRun(taskIn("145", domain.Running), rows, start.Add(time.Minute))
	if got := running.tabOf(""); got != partAgent {
		t.Errorf("a running task opens on %q, want the terminal", got)
	}
	ended := running
	ended.Live, ended.Result = false, &resultView{Name: "v1"}
	if got := ended.tabOf(""); got != partResult {
		t.Errorf("an ended task with a result opens on %q, want the result", got)
	}
	if got := ended.tabOf(partSetup); got != partActivity {
		t.Errorf("an address that names Setup opens on %q", got)
	}
	ended.Result = nil
	if got := ended.tabOf(""); got != partAgent {
		t.Errorf("an ended task with no result opens on %q, want the terminal", got)
	}
	if got := strings.Join(ended.tabs(), " "); got != "agent box activity" {
		t.Errorf("tabs = %q, want no result while nothing is published or has left the Box", got)
	}
}

func TestTheResultTabShowsOnceAResultOrAnOutputExistsAndAnAddressToItFallsBackBefore(t *testing.T) {
	rows := (&script{id: "145"}).setUp().rows
	v := buildRun(taskIn("145", domain.Running), rows, start.Add(time.Minute))
	if got := strings.Join(v.tabs(), " "); got != "agent box activity" {
		t.Errorf("tabs = %q, want no result tab", got)
	}
	if got := v.tabOf(partResult); got != partAgent {
		t.Errorf("the result address opens %q with nothing published, want the terminal", got)
	}
	if v.Produced.None != "" {
		t.Errorf("a live task with nothing out says %q in the conversation", v.Produced.None)
	}
	v.Produced.Items = []producedItem{{Text: "Pull request #4", Kind: "pr"}}
	if got := strings.Join(v.tabs(), " "); got != "result agent box activity" {
		t.Errorf("tabs = %q, want the result tab once something left the Box", got)
	}
	if got := v.tabOf(partResult); got != partResult {
		t.Errorf("the result address opens %q, want the result", got)
	}
}
