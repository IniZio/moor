package main

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A link of a repository moor's GitHub App is not installed on is refused with the page that installs it, which the agent
// gives the person in the thread, and not with the Repositories page, which cannot add a repository the App does not reach.
func TestAThreadLinkOfARepositoryTheAppIsNotInstalledOnIsRefusedWithTheInstallPage(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	text, isErr := r.propose(string(r.id), map[string]any{"why": "w", "repository": "example-org/nope"})
	if !isErr || !strings.Contains(text, "example-org/nope is not a repository moor's GitHub App is installed on") || !strings.Contains(text, linkInstall) || strings.Contains(text, "Repositories page") {
		t.Errorf("error %v %q, want the install page %s and no Repositories page", isErr, text, linkInstall)
	}
	if got := r.stored(t); len(got) != 0 {
		t.Errorf("a refused link kept %+v", got)
	}
}

// While moor cannot read the App's public name the refusal still names the step, and no page.
func TestAThreadLinkRefusalNamesTheStepWhileTheInstallPageIsUnknown(t *testing.T) {
	t.Parallel()
	got := domain.LinkUnknown("example-org/nope", "")
	if !strings.Contains(got, "A GitHub owner installs the App on it") || strings.Contains(got, "http") || strings.Contains(got, "Repositories page") {
		t.Errorf("refusal %q, want the owner's step with no page", got)
	}
}
