package web

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTaskSteerKeepsTheLineAsThePersonsMessageOnlyWhenItWasTyped(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	srv := g.portal(t)
	messages := func() []domain.MessageData {
		var out []domain.MessageData
		for _, r := range g.mem.Events("11") {
			var d domain.MessageData
			if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil {
				out = append(out, d)
			}
		}
		return out
	}
	asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "also add a test"})
	got := messages()
	if len(got) != 1 || got[0].Role != domain.RolePerson || got[0].Text != "also add a test" || got[0].Source != domain.SourceTyped || got[0].By == "" {
		t.Fatalf("rows %+v", got)
	}
	g.mu.Lock()
	g.states["11"] = domain.Cancelled
	g.mu.Unlock()
	asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "too late"})
	if got := messages(); len(got) != 1 {
		t.Errorf("a refused line was kept: %+v", got)
	}
}
