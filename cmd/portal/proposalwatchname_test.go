package main

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// watchByName has who watch the saved task named name the way the Repositories page keys the watch.
func watchByName(t *testing.T, who *browser, name string) {
	t.Helper()
	who.call(req{method: http.MethodPut, path: "/api/notify/levels", form: url.Values{"scope": {domain.SpecScope(domain.SpecName(name))}, "level": {"all"}, "label": {name}}}).has(t, http.StatusOK)
}

func TestAProposalWithNoTaskWaitsInTheInboxOfWhoWatchesItsSavedTaskByName(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, false)
	watchByName(t, p.ana, "PR evidence")
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q", isErr, text)
	}
	p.ana.call(get("", "/inbox?item=ask-1")).has(t, http.StatusOK, waiting(1), "nightly proposes a change to pr-evidence", "You watch PR evidence")
	p.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestAProposalOfASavedTaskOnlyAServiceSavedIsKeptWhenAPersonWatchesIt(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, false)
	const file = "tasks/licence-audit.yaml"
	spec := "name: Licence audit\non:\n  workflow_dispatch:\nprompt: Check the licences.\n"
	if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Text: spec, By: domain.ServicePerson("nightly")}); err != nil {
		t.Fatal(err)
	}
	watchByName(t, p.ana, "Licence audit")
	want := "Proposed a change to saved task licence-audit over v1. A person applies or drops it at /inbox?item=ask-1\n"
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "licence-audit", "note": "Name the licence", "edits": promptEdit("Check and name the licences.")}); isErr || text != want {
		t.Fatalf("error %v, %q, want %q", isErr, text, want)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1), "You watch Licence audit")
}
