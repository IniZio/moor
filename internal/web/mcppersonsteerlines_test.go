package web

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTaskSteerSaysItsTextMayBeManyLines(t *testing.T) {
	g := newPersonRig()
	list, err := agent(t, g.toolPortal(t, nil), "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if schema, _ := json.Marshal(tool.InputSchema); tool.Name == "task_steer" {
			textHas(t, "task_steer's inputs", string(schema), "it may be many lines")
		}
	}
}

func TestTaskSteerTypesALineOfThreeLinesOnceAndKeepsItAsOneMessage(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	srv := g.portal(t)
	review := "Please fix the first.\nThen the second.\n\nLast, the third."
	if text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": review}); isErr || text != "Sent to the agent.\n" {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if typed := g.kb.typed(); !slices.Equal(typed, []string{review}) {
		t.Errorf("typed %q, want the three lines as one", typed)
	}
	var kept []string
	for _, r := range g.mem.Events("11") {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil {
			kept = append(kept, d.Text)
		}
	}
	if !slices.Equal(kept, []string{review}) {
		t.Errorf("kept %q, want one message of the three lines", kept)
	}
}
