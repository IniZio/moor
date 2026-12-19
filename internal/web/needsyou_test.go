package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// blockTasks holds one needs-a-person note, as a store would.
type blockTasks struct {
	linkTasks
	note string
}

func (b blockTasks) NewestNote(_ context.Context, _ domain.TaskID, phase string) (domain.EventRow, bool, error) {
	if phase != domain.PhaseNeedsPerson || b.note == "" {
		return domain.EventRow{}, false, nil
	}
	raw, _ := json.Marshal(domain.NoteData{Text: b.note})
	return domain.EventRow{Kind: domain.KindNote, Data: raw, At: start}, true, nil
}

func TestARunningTaskWhoseAgentIsBlockedSaysItNeedsYouWithTheScreen(t *testing.T) {
	screen := "Make auto mode your default permission mode?\n❯ Yes\nNo, keep bypass permissions"
	s := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, screen)}}}
	named := taskIn("160", domain.Running)
	named.Harness = "claude"
	ctx := context.WithValue(context.Background(), personKey{}, named.StartedBy)
	w := s.waitsFor(ctx, named)
	if w == nil || w.Head != "claude needs you." || w.Screen != screen || waitTag(w) != "needs you" {
		t.Fatalf("wait %+v", w)
	}
	if !strings.Contains(w.Text, "Reply in the terminal;") || strings.Contains(w.Text, "Answer") {
		t.Errorf("the wait text %q does not call a person's turn a reply", w.Text)
	}
	var b strings.Builder
	if err := waitBox(runView{WaitsFor: w}).Render(ctx, &b); err != nil {
		t.Fatal(err)
	}
	if html := b.String(); !strings.Contains(html, "claude needs you.") || !strings.Contains(html, "Messages for claude wait until then.") || !strings.Contains(html, "No, keep bypass permissions") {
		t.Errorf("the wait box leaves out the head or the screen: %s", html)
	}
	if m := messageOf(taskIn("160", domain.Running), runView{WaitsFor: w}); !strings.Contains(m.Placeholder, "when the wait ends") {
		t.Errorf("message box %+v", m)
	}
	if w := s.waitsFor(ctx, taskIn("160", domain.Done)); w != nil {
		t.Errorf("a done task shows the wait %+v", w)
	}
	cleared := &server{deps: Deps{Tasks: blockTasks{note: domain.NoteText(domain.PhaseNeedsPerson, "cleared")}}}
	if w := cleared.waitsFor(ctx, taskIn("160", domain.Running)); w != nil {
		t.Errorf("an agent ready again shows the wait %+v", w)
	}
}
