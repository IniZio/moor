package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// editArgs are the edits as the model sends them.
func editArgs() []any {
	return []any{
		map[string]any{"key": "permissions.hosts", "value": "[fonts.example.com]"},
		map[string]any{"key": "harness", "remove": true},
	}
}

var wantEdits = []domain.SpecEdit{{Key: "permissions.hosts", Value: "[fonts.example.com]"}, {Key: "harness", Remove: true}}

func TestProposeOfATasksSpecByEditsGivesThePortalTheEditsAndNoText(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	text, isErr := callTool(t, srv, "propose", map[string]any{"why": "Allow fonts", "target": "task_spec", "edits": editArgs()})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this task's stored prompt over v2.") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if len(p.sent) != 1 || p.sent[0].Spec == nil || p.sent[0].Spec.Text != "" || !slices.Equal(p.sent[0].SpecEdits, wantEdits) {
		t.Errorf("sent %+v, want the edits %+v and no text", p.sent, wantEdits)
	}
}

func TestProposeOfARepoSpecByEditsGivesThePortalTheEditsAndNoText(t *testing.T) {
	p := newProposals()
	srv := proposePortal(t, p)
	edits := []any{map[string]any{"key": "setup", "value": "make setup"}}
	text, isErr := callTool(t, srv, "propose", map[string]any{"why": "Name the setup", "target": "repo_spec", "edits": edits})
	if isErr || !strings.HasPrefix(text, "Proposed a change to this repository's settings over v3.") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	if len(p.sent) != 1 || p.sent[0].Spec == nil || p.sent[0].Spec.Text != "" || !slices.Equal(p.sent[0].SpecEdits, []domain.SpecEdit{{Key: "setup", Value: "make setup"}}) {
		t.Errorf("sent %+v, want one edit and no text", p.sent)
	}
}

func TestProposeRefusesEditsGivenWithTextOrFilesOrForTheHomeBeforeAnythingIsKept(t *testing.T) {
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"edits and text for a task spec":  {map[string]any{"why": "w", "target": "task_spec", "text": "x", "edits": editArgs()}, "edits or text, not both"},
		"edits and text for a repo spec":  {map[string]any{"why": "w", "target": "repo_spec", "text": "x", "edits": editArgs()}, "edits or text, not both"},
		"edits with the old repo_spec":    {map[string]any{"why": "w", "repo_spec": "x", "edits": editArgs()}, "give one target"},
		"edits and files":                 {map[string]any{"why": "w", "target": "task_spec", "files": noteFiles[:1], "edits": editArgs()}, "give one target"},
		"edits for the home":              {map[string]any{"why": "w", "target": "home", "edits": editArgs()}, "give one target"},
		"edits and files for the home":    {map[string]any{"why": "w", "target": "home", "files": noteFiles[:1], "edits": editArgs()}, "give one target"},
		"edits with no target":            {map[string]any{"why": "w", "edits": editArgs()}, "give one target"},
		"an empty list of edits and none": {map[string]any{"why": "w", "target": "task_spec", "edits": []any{}}, "give edits or text"},
	}
	for name, c := range cases {
		p := newProposals()
		text, isErr := callTool(t, proposePortal(t, p), "propose", c.args)
		if !isErr || !strings.Contains(text, c.want) || len(p.sent) != 0 {
			t.Errorf("%s: error %v, text %q, sent %d, want a tool error with %q", name, isErr, text, len(p.sent), c.want)
		}
	}
}
