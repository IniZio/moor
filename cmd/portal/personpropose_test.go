package main

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const proposedSaved = "tasks/pr-evidence.yaml"

// proposeRig is a portal with the saved task pr-evidence at v1, ana who watches it, ben who does not, and a service
// token named nightly.
type proposeRig struct {
	*reachRig
	ana, ben *browser
	svc      string
}

func newProposeRig(t *testing.T, watch bool) *proposeRig {
	t.Helper()
	r := reachApp(t)
	if _, err := r.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	p := &proposeRig{reachRig: r, ana: r.as(ana), ben: r.as(ben)}
	p.svc = p.ana.mint("nightly")
	if watch {
		p.ana.call(req{method: http.MethodPut, path: "/api/notify/levels", form: url.Values{"scope": {"spec:PR evidence"}, "level": {"all"}, "label": {"PR evidence"}}}).has(t, http.StatusOK)
	}
	return p
}

// proposes calls the person-side propose tool as bearer and gives what the model reads and whether it is an error.
func (p *proposeRig) proposes(bearer string, args map[string]any) (string, bool) {
	p.t.Helper()
	return toolText(p.t, p.do(personCall(bearer, "propose", args)))
}

func promptEdit(value string) []map[string]any {
	return []map[string]any{{"key": "prompt", "value": value}}
}

func (p *proposeRig) newest() domain.SettingsVersion {
	p.t.Helper()
	v, err := p.store().LatestTaskSpec(context.Background(), proposedSaved)
	if err != nil {
		p.t.Fatal(err)
	}
	return v
}

func (p *proposeRig) decide(who *browser, ask, pick string) reply {
	p.t.Helper()
	return who.call(hx(req{method: http.MethodPost, path: "/inbox/asks/" + ask + "/answer", form: url.Values{"pick": {pick}}}))
}

const proposedAnswer = "Proposed a change to saved task pr-evidence over v1. A person applies or drops it at /inbox?item=ask-1\n"

func TestThePersonProposeToolTakesEditsOrTextAndRefusesNeitherAndBothInTheTasksWords(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"neither": {map[string]any{"task": "pr-evidence", "note": "Say it plainly"}, "give edits or text: edits change some keys, text is the whole spec\n"},
		"both":    {map[string]any{"task": "pr-evidence", "note": "Say it plainly", "text": evidenceSpec, "edits": promptEdit("x")}, "give edits or text, not both: edits change some keys, text is the whole spec\n"},
		"no note": {map[string]any{"task": "pr-evidence", "edits": promptEdit("x")}, "a proposal needs its note: the title line, then the reason\n"},
		"unknown": {map[string]any{"task": "ghost", "note": "Say it plainly", "edits": promptEdit("x")}, "no saved task is named \"ghost\". Saved tasks: PR evidence.\n"},
	} {
		if text, isErr := p.proposes(p.svc, c.args); !isErr || text != c.want {
			t.Errorf("%s: error %v, %q, want a refusal %q", name, isErr, text, c.want)
		}
	}
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Allow a ghost", "edits": []map[string]any{{"key": "permissions.tasks", "value": "[ghost]"}}}); !isErr ||
		!strings.Contains(text, "the proposed task spec has problems") || !strings.Contains(text, "no saved task is named \"ghost\"") {
		t.Errorf("a failed check: error %v, %q, want the save's refusal", isErr, text)
	}
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Break it", "edits": []map[string]any{{"key": "prompt.x.y", "value": "z"}}}); !isErr || !strings.Contains(text, "the edits do not apply") {
		t.Errorf("edits that do not apply: error %v, %q", isErr, text)
	}
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Same", "text": evidenceSpec}); !isErr || !strings.Contains(text, "the proposed task spec is the same as v1") {
		t.Errorf("no change: error %v, %q", isErr, text)
	}
	inboxPage := p.ana.call(get("", "/inbox"))
	inboxPage.has(t, http.StatusOK, waiting(0))
}

func TestAServiceTokenProposesEditsToASavedTaskAndItsWatcherSeesTheDiffInTheInbox(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly\nThe old prompt is vague", "edits": promptEdit("Show plain evidence.")})
	if isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q, want %q", isErr, text, proposedAnswer)
	}
	if got := p.newest(); got.N != 1 {
		t.Fatalf("the proposal moved the saved task to v%d", got.N)
	}
	page := p.ana.call(get("", "/inbox?item=ask-1"))
	page.has(t, http.StatusOK, waiting(1), "nightly proposes a change to pr-evidence", "Say it plainly", "Show plain evidence.", "You watch PR evidence",
		`name="pick" value="Apply"`, `name="pick" value="Drop"`, "Apply to v2", `hx-post="/inbox/asks/1/answer"`)
	p.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
	again, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly\nThe old prompt is vague", "edits": promptEdit("Show plain evidence.")})
	if isErr || again != proposedAnswer {
		t.Errorf("the same call again: error %v, %q, want the same proposal %q", isErr, again, proposedAnswer)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1))
}

func TestAServiceTokenProposesTheWholeTextOfASavedTask(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	whole := strings.Replace(evidenceSpec, "Show evidence for", "Show the evidence for", 1)
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Reword", "text": whole}); isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q", isErr, text)
	}
	p.decide(p.ana, "1", domain.ApplyAnswer).has(t, http.StatusOK)
	if got := p.newest(); got.N != 2 || got.Text != whole {
		t.Errorf("the saved task is %+v, want v2 with the whole text", got)
	}
}

func TestAPersonAppliesAServiceProposalAndTheSavedTaskKeepsItAsItsNextVersion(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr || text != proposedAnswer {
		t.Fatalf("error %v, %q", isErr, text)
	}
	p.decide(p.ana, "1", domain.ApplyAnswer).has(t, http.StatusOK, "Applied.")
	got := p.newest()
	if got.N != 2 || !strings.Contains(got.Text, "prompt: Show plain evidence.") || got.Note != "Say it plainly" || !strings.HasSuffix(string(got.SavedBy), "/3001") {
		t.Errorf("the saved task is %+v, want v2 with the edit, the note and ana as who applied it", got)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
	p.ana.call(get("", "/inbox?list=done")).has(t, http.StatusOK, "You applied: Say it plainly")
	p.ana.call(get("", "/api/task-specs/pr-evidence/versions")).has(t, http.StatusOK, "Say it plainly")
	p.decide(p.ana, "1", domain.ApplyAnswer).has(t, http.StatusConflict)
}

func TestAPersonDropsAServiceProposalAndTheSavedTaskStaysAsItWas(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	if _, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr {
		t.Fatal("refused")
	}
	p.decide(p.ana, "1", domain.DropAnswer).has(t, http.StatusOK, "Dropped.")
	if got := p.newest(); got.N != 1 {
		t.Errorf("a drop moved the saved task to v%d", got.N)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestAServiceTokenCannotApplyItsOwnProposal(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	if _, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr {
		t.Fatal("refused")
	}
	got := p.do(req{method: http.MethodPost, path: "/inbox/asks/1/answer", form: url.Values{"pick": {domain.ApplyAnswer}}, headers: map[string]string{"Authorization": "Bearer " + p.svc}})
	got.has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	if got := p.newest(); got.N != 1 {
		t.Errorf("a service token moved the saved task to v%d", got.N)
	}
}

func TestAProposalOverAVersionThatMovedOnIsStaleAtApplyAndSavesNothing(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, true)
	if _, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr {
		t.Fatal("refused")
	}
	moved := strings.Replace(evidenceSpec, "Show evidence for", "Prove it for", 1)
	if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Base: 1, Text: moved, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	p.decide(p.ana, "1", domain.ApplyAnswer).has(t, http.StatusConflict, "The saved task changed since this was proposed, so nothing was applied.")
	if got := p.newest(); got.N != 2 || got.Text != moved {
		t.Errorf("the saved task is %+v, want Ken's v2 untouched", got)
	}
}

// savedByAna saves v2 of pr-evidence as ana, so she is one of the people who saved it.
func (p *proposeRig) savedByAna() {
	p.t.Helper()
	people, err := p.store().KnownPeople(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	i := slices.IndexFunc(people, func(x domain.Person) bool { return strings.HasSuffix(string(x), "/3001") })
	if i < 0 {
		p.t.Fatalf("ana is not known among %v", people)
	}
	text := strings.Replace(evidenceSpec, "Show evidence for", "Show the evidence for", 1)
	if _, err := p.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Base: 1, Text: text, By: people[i]}); err != nil {
		p.t.Fatal(err)
	}
}

const proposedOverV2 = "Proposed a change to saved task pr-evidence over v2. A person applies or drops it at /inbox?item=ask-1\n"

func TestAProposalOfASavedTaskNobodyWatchesReachesThePeopleWhoSavedIt(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, false)
	p.seed(fromSavedSpec(on(seeded("31", 5, domain.Done, "Kim"), docsSite), "pr-evidence"))
	p.savedByAna()
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr || text != proposedOverV2 {
		t.Fatalf("error %v, %q", isErr, text)
	}
	p.ana.call(get("", "/inbox")).has(t, http.StatusOK, waiting(1), "nightly proposes a change to pr-evidence", "You saved pr-evidence")
	p.ben.call(get("", "/inbox")).has(t, http.StatusOK, waiting(0))
}

func TestASaverStillOpensAProposalWithNoTaskAfterItsSavedTaskRunsOnAnotherRepository(t *testing.T) {
	t.Parallel()
	p := newProposeRig(t, false)
	p.seed(fromSavedSpec(on(seeded("31", 5, domain.Done, "Kim"), shopWeb), "pr-evidence"))
	p.savedByAna()
	if _, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr {
		t.Fatal("refused")
	}
	p.seed(fromSavedSpec(on(seeded("32", 0, domain.Done, "Kim"), docsSite), "pr-evidence"))
	p.ana.call(get("", "/inbox?item=ask-1")).has(t, http.StatusOK, waiting(1), "Say it plainly", "You saved pr-evidence", "Apply to v3", `hx-post="/inbox/asks/1/answer"`)
}
