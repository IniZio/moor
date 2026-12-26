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
	ended.Live, ended.Outputs = false, oneOutput(resultView{Name: "v1"})
	if got := ended.tabOf(""); got != partResult {
		t.Errorf("an ended task with a result opens on %q, want the result", got)
	}
	if got := ended.tabOf(partSetup); got != partActivity {
		t.Errorf("an address that names Setup opens on %q", got)
	}
	ended.Outputs = nil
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
	if got := strings.Join(v.tabs(), " "); got != "agent box activity result" {
		t.Errorf("tabs = %q, want the result tab last once something left the Box", got)
	}
	if got := v.tabOf(partResult); got != partResult {
		t.Errorf("the result address opens %q, want the result", got)
	}
}

func TestTheAskMarkIsHeatherOnlyForAViewerTheQuestionWasSentTo(t *testing.T) {
	draw := func(toMe bool) string {
		var out strings.Builder
		a := askView{ID: "1", Text: "Which one?", State: askOpen, ToMe: toMe}
		if err := openAsk(runView{}, a).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := draw(true); !strings.Contains(got, "mo-needs") || strings.Contains(got, "mo-char") {
		t.Errorf("the asked viewer's card lacks the heather mark or carries a bird:\n%s", got)
	}
	if got := draw(false); strings.Contains(got, "mo-needs") || !strings.Contains(got, `data-kind="slot"`) || strings.Contains(got, "mo-char") {
		t.Errorf("another viewer's card does not carry the plain waiting mark:\n%s", got)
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
