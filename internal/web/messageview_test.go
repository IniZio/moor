package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func drawBody(t *testing.T, v runView, part string) string {
	t.Helper()
	var out strings.Builder
	if err := runBody(v, part).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestConversationRowsDrawAsTheThreadAndNotRaw(t *testing.T) {
	task := taskIn("7", domain.Running)
	task.Prompt = "Move the CI images to Node 22"
	s := new(script).setUp()
	s.add(min2(1, 0), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "Also check .nvmrc", Source: domain.SourceTyped})
	s.add(min2(1, 1), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Looking for the pins.\n\nFound two.", Source: domain.SourceTranscript, ID: "m1"})
	s.add(min2(1, 2), domain.KindTool, domain.ToolData{ID: "t1", Name: "Bash", Title: "grep -rn node: docker/", Status: domain.ToolInProgress})
	s.add(min2(1, 3), domain.KindPlan, domain.PlanData{Entries: []domain.PlanEntry{{Text: "Find pins", Status: domain.ToolCompleted}, {Text: "Change pins", Status: domain.ToolInProgress}}})
	html := drawBody(t, buildRun(task, s.rows, start.Add(min2(2, 0))), "agent")
	for _, want := range []string{
		`data-from="person"`, "Move the CI images to Node 22", "Also check .nvmrc",
		`data-from="agent"`, "<p>Found two.</p>", "grep -rn node: docker/", `data-status="running"`,
		"Plan · 1 of 2 done", `data-state="now"`, `role="log"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, "&#34;role&#34;") {
		t.Error("a row is shown raw")
	}
	if strings.Contains(html, `class="tin`) {
		t.Error("a task with a conversation takes its words in the message form, not the terminal's line")
	}
}

func TestATaskWithNoAgentRowsReadsAsThePromptAndStatus(t *testing.T) {
	task := taskIn("7", domain.Running)
	task.Prompt = "Ask about the pins"
	task.Harness = "grok"
	v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
	html := drawBody(t, v, "agent")
	for _, want := range []string{"Ask about the pins", `class="os-conversation-status"`, "grok is working", `id="term"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, "os-conversation-activity") {
		t.Error("a task with no tool rows shows tool rows")
	}
}

func TestActivityHoldsTheStepsAndTheStageHasThreeTabs(t *testing.T) {
	v := buildRun(taskIn("7", domain.Running), new(script).setUp().rows, start.Add(min2(2, 0)))
	html := drawBody(t, v, "setup")
	for _, want := range []string{">Agent<", ">Box<", ">Activity<", `id="ledger"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(html, ">Setup<") || strings.Contains(html, ">Result<") || !strings.Contains(html, `<div class="mo-run-pane" data-part="agent" hidden>`) {
		t.Error("the page keeps the old tabs or draws the terminal on Activity")
	}
}

// The reply box is one box: every tab of a task shows the same one, with the placeholder its state gives.
func TestEveryTabShowsTheSameReplyBoxWithTheStatesPlaceholder(t *testing.T) {
	for _, st := range []domain.State{domain.Queued, domain.Starting, domain.Running} {
		task := domain.Task{ID: "9", State: st}
		want := `placeholder="` + messageOf(task, runView{}).Placeholder + `"`
		for _, tab := range []string{partAgent, partBox, partActivity} {
			v := runView{Message: messageOf(task, runView{}), NotStarted: st.NotStarted()}
			v.Row.ID = "9"
			html := drawBody(t, v, tab)
			if n := strings.Count(html, "os-composer-input"); n != 1 || !strings.Contains(html, want) || strings.Contains(html, `id="tin"`) {
				t.Errorf("the %s tab of a %s task has %d reply boxes, want one with %s:\n%s", tab, st, n, want, html)
			}
		}
	}
	if p := messageOf(domain.Task{State: domain.Queued}, runView{}).Placeholder; p != "Message the agent. It reads it once it starts." {
		t.Errorf("a queued task's placeholder is %q", p)
	}
}

// The message box names the agent when the task knows it, and always asks for a message.
func TestTheMessageBoxNamesTheAgent(t *testing.T) {
	named := runView{Facts: factsView{Harness: "codex"}}
	waiting := named
	waiting.WaitsFor = &waitView{Kind: domain.WaitModelLimit}
	for _, c := range []struct {
		state domain.State
		v     runView
		want  string
	}{
		{domain.Queued, named, "Message codex. It reads it once it starts."},
		{domain.Starting, named, "Message codex. It reads it once it starts."},
		{domain.Running, named, "Message codex"},
		{domain.Running, waiting, "Message codex. It reads it when the wait ends."},
		{domain.Done, named, "Message codex to start it again"},
		{domain.Done, runView{}, "Message the agent to start it again"},
	} {
		if got := messageOf(domain.Task{State: c.state}, c.v).Placeholder; got != c.want {
			t.Errorf("%s: %q, want %q", c.state, got, c.want)
		}
	}
}

// A person who may only read gets the locked line, and never a reply box, on every tab of a running task: the Agent tab
// shows exactly what Activity does.
func TestAReaderSeesTheSameLockedLineAndNoReplyBoxOnEveryTab(t *testing.T) {
	task := domain.Task{ID: "9", State: domain.Running}
	const locked = "Only people on the repository may steer this task."
	v := runView{Locked: locked, ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}}
	v.Row.ID = "9"
	v.Message = messageOf(task, v)
	if v.Message.Mode != messageLocked {
		t.Fatalf("a reader's message is %+v, want the locked line", v.Message)
	}
	activity := messageFoot(t, v, partActivity)
	if !strings.Contains(activity, locked) {
		t.Errorf("Activity shows %q, want the locked line", activity)
	}
	for _, tab := range []string{partAgent, partBox} {
		if got := messageFoot(t, v, tab); got != activity {
			t.Errorf("the %s tab shows %q, Activity %q", tab, got, activity)
		}
	}
	if html := drawBody(t, v, partAgent); !strings.Contains(html, `data-readonly="true"`) {
		t.Error("a reader's terminal is not read-only")
	}
}

// messageFoot is what stands under the conversation on tab of v, which must hold no reply box when v is locked.
func messageFoot(t *testing.T, v runView, tab string) string {
	t.Helper()
	html := drawBody(t, v, tab)
	from, to := strings.Index(html, `id="msg"`), strings.Index(html, `<section class="mo-run-stage"`)
	if from < 0 || to < from {
		t.Fatalf("the %s tab has no message line:\n%s", tab, html)
	}
	if v.Locked != "" && (strings.Contains(html, "os-composer") || strings.Contains(html, "<textarea")) {
		t.Errorf("the %s tab gives a reader a reply box:\n%s", tab, html)
	}
	return html[from:to]
}
