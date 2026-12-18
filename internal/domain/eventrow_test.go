package domain

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestConversationRowsRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 18, 1, 2, 3, 0, time.UTC)
	for name, in := range map[string]any{
		"message": MessageData{Role: RolePerson, By: "ada@example.com", Text: "go on", Source: SourceTyped},
		"agent":   MessageData{Role: RoleAgent, Text: "done", Source: SourceTranscript, ID: "m1"},
		"tool":    ToolData{ID: "c1", Name: "Bash", Title: "ls", Status: ToolCompleted, Started: at, Ended: at},
		"plan":    PlanData{Entries: []PlanEntry{{Text: "read", Status: ToolInProgress}}},
	} {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out := reflect.New(reflect.TypeOf(in))
		if err := json.Unmarshal(raw, out.Interface()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(out.Elem().Interface(), in) {
			t.Errorf("%s: got %+v want %+v", name, out.Elem().Interface(), in)
		}
	}
	raw, _ := json.Marshal(MessageData{Role: RoleAgent, Text: "x"})
	if string(raw) != `{"role":"agent","text":"x"}` {
		t.Errorf("an agent message carries no person or id: %s", raw)
	}
	if KindMessage != "message" || KindTool != "tool" || KindPlan != "plan" {
		t.Error("kind names changed")
	}
}
