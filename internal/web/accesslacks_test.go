package web

import (
	"context"
	"strings"
	"testing"
)

// oldLackNote is the note tasks started before the line was dropped still hold.
const oldLackNote = "GitHub access: CI results are not readable: the moor GitHub App on example-org lacks Checks: read and Commit statuses: read. An organisation owner can approve them in the App's settings."

func TestATaskWithAnOldNoteAboutCIResultsHasNoLineAboutThemInItsDetailsOrTaskRead(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	if _, err := g.svc.RecordNote(context.Background(), "11", oldLackNote); err != nil {
		t.Fatal(err)
	}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.Repositories, d.Blocked = shopRepositories(), noRefused{} })
	head, isErr := asPerson(t, srv, "mia.session", "task_read", map[string]any{"task": "11"})
	if isErr || strings.Contains(head, "\nGitHub access: CI results") || strings.Count(head, "\nGitHub access:") != 1 {
		t.Errorf("task_read says %q, want one GitHub access line of its own and none about CI results", head)
	}
	page := sayings(accessRig{g: g, srv: srv}.get(t, "/tasks/11", false))
	if !strings.Contains(page, "GitHub access none") || strings.Contains(page, "CI results") {
		t.Errorf("the page says %s, want the access and no line about CI results", page)
	}
}
