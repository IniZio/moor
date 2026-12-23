package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const keptSentence = "The Try kept this proposal. No one decides it during a Try, so go on as if it were dropped."

// measuredBy is a running task of a Try that Mia started, which holds version 1 of the saved task it runs.
func measuredBy(id string) domain.Task {
	t := measured(id)
	t.StartedBy, t.SpecVersion = "Mia", 1
	return t
}

// keptNotes counts the notes of the task that say the Try kept a proposal with title.
func (a *app) keptNotes(id, title string) int {
	a.t.Helper()
	rows, err := a.store().EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		a.t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Kind == domain.KindNote && strings.Contains(string(r.Data), "The Try kept a proposal: "+title) {
			n++
		}
	}
	return n
}

// saveTaskSpecs saves each text as the next version of the saved task in file.
func (a *app) saveTaskSpecs(file string, texts ...string) {
	a.t.Helper()
	for base, text := range texts {
		if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: file, Base: base, Text: text, By: "Ken"}); err != nil {
			a.t.Fatal(err)
		}
	}
}

// proposeKeptTwice calls the propose tool twice with args and fails unless each call gets the sentence of a kept proposal.
func (a *app) proposeKeptTwice(id string, args map[string]any) {
	a.t.Helper()
	for range 2 {
		if text, isErr := a.propose(id, args); isErr || text != keptSentence {
			a.t.Fatalf("error %v, text %q, want the sentence of a kept proposal", isErr, text)
		}
	}
}

// hasNoAsks fails when the task holds an ask: a Try's proposal is none.
func (a *app) hasNoAsks(id string) {
	a.t.Helper()
	if asks, err := a.store().Asks(context.Background(), domain.TaskID(id)); err != nil || len(asks) != 0 {
		a.t.Errorf("asks %+v (%v), want none", asks, err)
	}
}

func TestAProposalOfATaskATryStartedIsKeptApartAndOpensNothingOnGitHub(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	r.app.seed(measuredBy("43"))
	const title = "Run the dependency check at seven"
	r.app.do(proposeReq("43", r.app.taskToken("43"), "p1")).has(t, http.StatusOK, `"answered":true`, `"answer":"`+keptSentence+`"`)
	r.app.do(proposeReq("43", r.app.taskToken("43"), "p1")).has(t, http.StatusOK, `"answer":"`+keptSentence+`"`)
	db := r.app.store()
	got, err := db.KeptProposals(context.Background(), "43")
	if err != nil || len(got) != 1 || got[0].Key != "p1" || got[0].Spec != nil || len(got[0].Files) != 2 ||
		got[0].Files[0] != (domain.ProposedFile{Path: depFile, Text: depNewer}) || !strings.HasPrefix(got[0].Text, title) {
		t.Fatalf("kept %+v (%v), want one proposal p1 with its two files, asked for twice", got, err)
	}
	if asks, err := db.Asks(context.Background(), "43"); err != nil || len(asks) != 0 {
		t.Errorf("asks %+v (%v), want none: a Try's proposal is no ask", asks, err)
	}
	if opened := r.gh.Opened(); len(opened) != 0 {
		t.Errorf("pull requests %+v, want none", opened)
	}
	if text, ok := r.gh.BranchFile(homePath, "moor/task-43-p1", depFile); ok || text != "" {
		t.Errorf("the branch of the proposal holds %q (%v), want no branch", text, ok)
	}
	if task := r.app.loadTask("43"); task.State != domain.Running {
		t.Errorf("the task is %s, want it still running", task.State)
	}
	if n := r.app.keptNotes("43", title); n != 1 {
		t.Errorf("%d notes say the Try kept the proposal, want one for the two calls", n)
	}
}

func TestAKeptProposalReachesNeitherTheStartersInboxNorANotice(t *testing.T) {
	t.Parallel()
	r := newHeaderEditRig(t)
	r.app.seed(measuredBy("43"))
	r.app.do(proposeReq("43", r.app.taskToken("43"), "p1")).has(t, http.StatusOK, keptSentence)
	r.app.do(get("Mia", "/inbox/count")).has(t, http.StatusOK, `id="inbox-n"></span>`)
	inboxOf(r.app, "Mia").has(t, http.StatusOK, waiting(0))
	inboxOf(r.app, "Mia").lacks(t, "Run the dependency check at seven")
	notices, err := r.app.store().ClaimNotices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notices {
		if n.Ask != nil {
			t.Errorf("moor claimed a notice of ask %d (%s), want none for a kept proposal", n.Ask.ID, n.Ask.Text)
		}
	}
}

func TestAProposedTextOfASavedTaskIsKeptOverTheVersionTheArmRunsAndSavesNothing(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	armText := evidenceSpec
	movedOn := strings.Replace(evidenceSpec, "types: [opened, synchronize]", "types: [opened]", 1)
	a.seed(measuredBy("43"))
	db := a.store()
	a.saveTaskSpecs("tasks/pr-evidence.yaml", armText, movedOn)
	args := map[string]any{"why": "Show the evidence twice", "target": "task_spec", "edits": []map[string]any{{"key": "prompt", "value": "Show the evidence twice."}}}
	a.proposeKeptTwice("43", args)
	got, err := db.KeptProposals(context.Background(), "43")
	if err != nil || len(got) != 1 || got[0].Files != nil || got[0].Spec == nil || got[0].Spec.File != "tasks/pr-evidence.yaml" || got[0].Spec.Base != 1 {
		t.Fatalf("kept %+v (%v), want one proposal of tasks/pr-evidence.yaml over v1", got, err)
	}
	if text := got[0].Spec.Text; !strings.Contains(text, "prompt: Show the evidence twice.") || !strings.Contains(text, "types: [opened, synchronize]") {
		t.Errorf("the kept text is %q, want the edit applied to v1, the text the arm runs, and not to v2", text)
	}
	if v, err := db.LatestTaskSpec(context.Background(), "tasks/pr-evidence.yaml"); err != nil || v.N != 2 || v.Text != movedOn {
		t.Errorf("the saved task is v%d (%v), want v2 untouched", v.N, err)
	}
	a.hasNoAsks("43")
	if task := a.loadTask("43"); task.State != domain.Running || task.SpecVersion != 1 {
		t.Errorf("the task is %s at spec v%d, want it running at v1", task.State, task.SpecVersion)
	}
	if n := a.keptNotes("43", "Show the evidence twice"); n != 1 {
		t.Errorf("%d notes say the Try kept the proposal, want one", n)
	}
}

func TestAProposedTextOfTheRepositorySettingsIsKeptOverTheVersionTheArmStartedUnder(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	a.saveSpec(shopWeb, 1, specFonts)
	a.seed(measuredBy("43"))
	db := a.store()
	if _, err := db.KeepLock(context.Background(), "43", domain.Lock{RepoSpec: "v1 sha256:0a0a0a0a0a0a"}); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"why": "Allow cdn.example.com", "target": "repo_spec", "edits": []map[string]any{{"key": "hosts", "value": "[download.redis.io, cdn.example.com]"}}}
	a.proposeKeptTwice("43", args)
	got, err := db.KeptProposals(context.Background(), "43")
	if err != nil || len(got) != 1 || got[0].Spec == nil || got[0].Spec.File != "" || got[0].Spec.Base != 1 || !strings.Contains(got[0].Spec.Text, "cdn.example.com") {
		t.Fatalf("kept %+v (%v), want one proposal of the repository settings over v1", got, err)
	}
	if v, err := db.LatestRepoSpec(context.Background(), shopWeb); err != nil || v.N != 2 || v.Text != specFonts {
		t.Errorf("the repository settings are v%d (%v), want v2 untouched", v.N, err)
	}
	a.hasNoAsks("43")
}

// keptNone fails when the Try kept a proposal of the task: a refused call keeps nothing.
func (a *app) keptNone(id string) {
	a.t.Helper()
	if got, err := a.store().KeptProposals(context.Background(), domain.TaskID(id)); err != nil || len(got) != 0 {
		a.t.Errorf("kept %+v (%v), want no proposal", got, err)
	}
}

func TestAProposalOfATaskATryMeasuresThatWaitsForItsStartedTasksIsRefusedAndKeepsNothing(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	waiting := measuredBy("43")
	waiting.State, waiting.Awaits = domain.Waiting, domain.AwaitsStarted
	r.app.seed(waiting)
	r.app.do(proposeReq("43", r.app.taskToken("43"), "p1")).has(t, http.StatusConflict, "end your turn", domain.StartsEndedPrefix)
	r.app.keptNone("43")
	r.app.hasNoAsks("43")
	if n := r.app.keptNotes("43", "Run the dependency check at seven"); n != 0 {
		t.Errorf("%d notes say the Try kept a proposal, want none", n)
	}
	if task := r.app.loadTask("43"); !task.WaitsForStarted() {
		t.Errorf("the task is %s waiting for %q, want it still waiting for its started tasks", task.State, task.Awaits)
	}
}

func TestAProposalOfAHomeChangeOfATaskATryMeasuresIsRefusedWhenTheHomeIsNotOnGitHubAndKeepsNothing(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.seed(measuredBy("43"))
	a.do(proposeReq("43", a.taskToken("43"), "p1")).has(t, http.StatusConflict, "the organisation home is not on a forge, so it takes no proposed change")
	a.keptNone("43")
	a.hasNoAsks("43")
	if n := a.keptNotes("43", "Run the dependency check at seven"); n != 0 {
		t.Errorf("%d notes say the Try kept a proposal, want none", n)
	}
}

const (
	draftCron  = "0 7 * * 1"
	draftBody  = "Check the dependencies, majors first."
	editedBody = "Check the dependencies, then the lockfile."
)

// draftKeptRig saves a v2 of the dependency check that moves its cron, then starts a Try of a draft over v1 whose
// text moves it to draftCron and the prompt to draftBody, with hosts when withHosts says so. It gives the Try's two tasks.
func draftKeptRig(t *testing.T, withHosts bool) (*tryRig, map[string]domain.Task) {
	t.Helper()
	r := newTryRigWith(t, "")
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": strings.Replace(dependencySpec, "0 6 * * 1", "0 8 * * 1", 1)})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	draft := strings.Replace(strings.Replace(dependencySpec, "0 6 * * 1", draftCron, 1), "Check the dependencies.", draftBody, 1)
	if withHosts {
		draft = strings.Replace(draft, depGrant, depGrant+"  hosts:\n    - "+advisoryHost+"\n", 1)
	}
	b, _ = json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": draft, "base_version": 1})
	mia.call(specTry("/api/tries", string(b))).has(t, http.StatusCreated)
	return r, r.byArm("1")
}

// keptOne is the one proposal the Try kept for the task.
func (a *app) keptOne(id domain.TaskID) domain.KeptProposal {
	a.t.Helper()
	got, err := a.store().KeptProposals(context.Background(), id)
	if err != nil || len(got) != 1 || got[0].Spec == nil {
		a.t.Fatalf("kept %+v (%v), want one proposal of a saved task", got, err)
	}
	return got[0]
}

func TestAProposedTextOfATaskThatRunsADraftIsKeptOverTheDraftAndItsBaseAndSavesNothing(t *testing.T) {
	t.Parallel()
	r, arms := draftKeptRig(t, false)
	cand := arms["cand"]
	args := map[string]any{"why": "Then the lockfile", "target": "task_spec", "edits": []map[string]any{{"key": "prompt", "value": editedBody}}}
	r.app.proposeKeptTwice(string(cand.ID), args)
	got := r.app.keptOne(cand.ID).Spec
	if got.File != "tasks/dependency-check.yaml" || got.Base != 1 {
		t.Errorf("kept %s over v%d, want tasks/dependency-check.yaml over v1, the version the draft was made over", got.File, got.Base)
	}
	if !strings.Contains(got.Text, draftCron) || !strings.Contains(got.Text, "prompt: "+editedBody) || strings.Contains(got.Text, draftBody) || strings.Contains(got.Text, "0 8 * * 1") {
		t.Errorf("the kept text is %q, want the draft's cron and the edit, and neither the draft's prompt nor v2's cron", got.Text)
	}
	if v, err := r.app.store().LatestTaskSpec(context.Background(), "tasks/dependency-check.yaml"); err != nil || v.N != 2 {
		t.Errorf("the saved task is v%d (%v), want v2 and no new version", v.N, err)
	}
	r.app.hasNoAsks(string(cand.ID))
	if n := r.app.keptNotes(string(cand.ID), "Then the lockfile"); n != 1 {
		t.Errorf("%d notes say the Try kept the proposal, want one", n)
	}
}

func TestAProposedTextOfTheBaselineOfADraftTryIsKeptOverItsOwnVersionWithNoLineOfTheDraft(t *testing.T) {
	t.Parallel()
	r, arms := draftKeptRig(t, false)
	base := arms["base"]
	args := map[string]any{"why": "Then the lockfile", "target": "task_spec", "edits": []map[string]any{{"key": "prompt", "value": editedBody}}}
	r.app.proposeKeptTwice(string(base.ID), args)
	got := r.app.keptOne(base.ID).Spec
	if got.Base != 1 || !strings.Contains(got.Text, "prompt: "+editedBody) || !strings.Contains(got.Text, "0 6 * * 1") || strings.Contains(got.Text, draftCron) || strings.Contains(got.Text, draftBody) {
		t.Errorf("kept over v%d with text %q, want v1's text with the edit and no line of the draft", got.Base, got.Text)
	}
}

func TestAnEditThatNamesAKeyOnlyTheDraftHasAppliesForTheCandidate(t *testing.T) {
	t.Parallel()
	r, arms := draftKeptRig(t, true)
	cand := arms["cand"]
	args := map[string]any{"why": "Drop the host", "target": "task_spec", "edits": []map[string]any{{"key": "permissions.hosts", "remove": true}}}
	r.app.proposeKeptTwice(string(cand.ID), args)
	got := r.app.keptOne(cand.ID).Spec
	if strings.Contains(got.Text, advisoryHost) || !strings.Contains(got.Text, "prompt: "+draftBody) || got.Base != 1 {
		t.Errorf("kept over v%d with text %q, want the draft without its hosts over v1", got.Base, got.Text)
	}
}
