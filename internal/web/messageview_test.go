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

func TestATaskWithNoAgentRowsReadsAsThePromptAnStatusAndKeepsTheTerminalLine(t *testing.T) {
	task := taskIn("7", domain.Running)
	task.Prompt = "Ask about the pins"
	task.Harness = "grok"
	v := buildRun(task, new(script).setUp().rows, start.Add(min2(2, 0)))
	html := drawBody(t, v, "agent")
	for _, want := range []string{"Ask about the pins", `class="os-conversation-status"`, "grok is working", `class="tin os-composer"`, `id="term"`} {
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
