package main

import (
	"net/http"
	"testing"
)

func TestTheInboxStreamTellsOfAProposalWithNoTask(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0), `sse-connect="/api/inbox/events?since=`)
	cookie := "__Host-moor_session=" + p.ana.cookies["__Host-moor_session"].Value
	frames := streamOf(t, p.handler, "/api/inbox/events?since=none", map[string]string{"Cookie": cookie})
	first := next(t, frames)
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if f := next(t, frames); f.typ != "inbox" || f.data == first.data {
		t.Fatalf("a proposal with no task told %+v after %+v", f, first)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1))
}
