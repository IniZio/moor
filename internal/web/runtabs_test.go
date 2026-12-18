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
	if got := strings.Join(ended.tabs(), " "); got != "result agent box activity" {
		t.Errorf("tabs = %q, want the four every task has", got)
	}
}

func TestTheHeadHoldsOneButtonAndTheMenuHoldsAgentSaveAsAndEnd(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Facts: factsView{State: "Done", Harness: "claude"}}
	v.Actions = actionsView{Rerun: true, End: true, SaveAs: true}
	var out strings.Builder
	if err := runEnd(v, false).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	menu := html[strings.Index(html, `id="run-menu"`):]
	for _, want := range []string{"Save as a task", `commandfor="rerun"`, `hx-post="/api/tasks/9/end"`} {
		if !strings.Contains(menu, want) {
			t.Errorf("the menu lacks %q:\n%s", want, menu)
		}
	}
	before := html[:strings.Index(html, `id="run-menu"`)]
	for _, bad := range []string{"<select", "<input", "Save as a task", ">End<"} {
		if strings.Contains(before, bad) {
			t.Errorf("the head outside the menu holds %q:\n%s", bad, before)
		}
	}
	if got := strings.Count(before, `data-variant="primary"`); got != 1 || !strings.Contains(before, ">Re-run<") {
		t.Errorf("the head has %d primary buttons, want one Re-run:\n%s", got, before)
	}
}

func TestTheMenuOpensDialogsForTheNameAndTheAgent(t *testing.T) {
	v := runView{Row: rowView{ID: "9"}, Actions: actionsView{Rerun: true, SaveAs: true}}
	var dialogs strings.Builder
	if err := runDialogs(v).Render(context.Background(), &dialogs); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="rerun-agent"`, `id="save-as"`, `name="slug"`} {
		if !strings.Contains(dialogs.String(), want) {
			t.Errorf("the menu's dialogs lack %q", want)
		}
	}
}
