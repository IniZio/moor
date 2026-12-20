package transcript

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestTheClaudeParserReadsMessagesToolCallsAndThePlanAndLeavesTheRestOut(t *testing.T) {
	r, ok := For("claude")
	if !ok || r.Parser == nil {
		t.Fatal("claude has no parser")
	}
	raw, err := os.ReadFile("testdata/claude_items.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	p := r.Parser()
	var got []Item
	for _, l := range splitLines(raw) {
		got = append(got, p.Line(l)...)
	}
	read := domain.ToolData{ID: "toolu_read", Name: "Read", Title: "Read internal/web/run.go", Status: domain.ToolInProgress, Started: at("2026-12-01T10:00:03Z")}
	bash := domain.ToolData{ID: "toolu_bash", Name: "Bash", Title: "Ran go test ./...", Detail: "go test ./...\nmore", Status: domain.ToolInProgress, Started: at("2026-12-01T10:00:05Z")}
	want := []Item{
		{domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: "Fix the title on the run page.", Source: domain.SourceTranscript, ID: "u1", At: at("2026-12-01T10:00:00Z")}},
		{domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "I will read the page first.", Source: domain.SourceTranscript, ID: "a2", At: at("2026-12-01T10:00:02Z")}},
		{domain.KindTool, read},
		{domain.KindPlan, domain.PlanData{ID: "toolu_todo", Entries: []domain.PlanEntry{{Text: "Read the page", Status: domain.ToolInProgress}, {Text: "Fix the title", Status: domain.ToolPending}}}},
		{domain.KindTool, withEnd(read, domain.ToolCompleted, "2026-12-01T10:00:04Z")},
		{domain.KindTool, bash},
		{domain.KindTool, withEnd(bash, domain.ToolFailed, "2026-12-01T10:00:06Z")},
		{domain.KindTool, domain.ToolData{ID: "toolu_mcp", Name: "mcp__moor__ask", Title: "moor.ask", Status: domain.ToolInProgress, Started: at("2026-12-01T10:00:07Z")}},
		{domain.KindTool, domain.ToolData{ID: "toolu_grep", Name: "Grep", Title: "Searched func Title", Status: domain.ToolInProgress, Started: at("2026-12-01T10:00:07Z")}},
		{domain.KindTool, domain.ToolData{ID: "toolu_other", Name: "WebFetch", Title: "WebFetch", Status: domain.ToolInProgress, Started: at("2026-12-01T10:00:07Z")}},
		{domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Done.", Source: domain.SourceTranscript, ID: "a6", At: at("2026-12-01T10:00:09Z")}},
	}
	diff(t, got, want)
}

func diff(t *testing.T, got, want []Item) {
	t.Helper()
	for i := range max(len(got), len(want)) {
		if g, w := at2(got, i), at2(want, i); !reflect.DeepEqual(g, w) {
			t.Errorf("item %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

func at2(items []Item, i int) any {
	if i < len(items) {
		return items[i]
	}
	return nil
}

func withEnd(d domain.ToolData, status, end string) domain.ToolData {
	d.Status, d.Ended = status, at(end)
	return d
}

func TestAHarnessWithNoReaderHasNoParser(t *testing.T) {
	if _, ok := For("grok"); ok {
		t.Error("grok has a reader")
	}
}

// A background command's end, as Claude Code 2.1.326 typed it into a session on a task, is a finished step, not a
// person's line.
func TestABackgroundCommandsNotificationIsAFinishedStepNotAPersonsLine(t *testing.T) {
	raw, err := os.ReadFile("testdata/claude_notification.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	got := newClaudeParser().Line(splitLines(raw)[0])
	summary := `Background command "sleep 25; cd /workspace/shop-web && npm test 2>&1 | grep -E '^# (pass|fail)|-1 !== 5'" completed (exit code 0)`
	want := []Item{{domain.KindTool, domain.ToolData{
		ID: "notify-n1", Name: "BackgroundTask", Status: domain.ToolCompleted, Title: shorten(summary), Detail: summary,
		Started: at("2026-12-20T11:58:41Z"), Ended: at("2026-12-20T11:58:41Z"),
	}}}
	diff(t, got, want)
}
