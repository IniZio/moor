package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const ownTookEffect = "Took effect: v%d of this task's stored prompt is saved. It gives no more access, so no person applies it.\n"

// ownWaits is what the agent reads of a proposal of its own stored prompt over v1 that waits for a person.
const ownWaits = "Proposed a change to this task's stored prompt over v1. A person applies or drops it on the task page or, when the task has a Slack thread, on its card there; " +
	"the decision arrives as a message that starts \"moor answer to ask 1:\". End your turn to wait for it, or carry on with work that does not need it.\n"

func ownHosts(v1 string, hosts ...string) string {
	return strings.Replace(v1, "permissions:\n", "permissions:\n  hosts: ["+strings.Join(hosts, ", ")+"]\n", 1)
}

// wantOwn fails unless task id's own spec is version n holding text.
func (a *app) wantOwn(id string, n int, text string) domain.SettingsVersion {
	a.t.Helper()
	v, err := a.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile(domain.TaskID(id)))
	if err != nil || v.N != n || v.Text != text {
		a.t.Fatalf("own spec of %s is v%d (%v):\n%s\nwant v%d:\n%s", id, v.N, err, v.Text, n, text)
	}
	return v
}

func TestAnAgentsChangeToItsOwnPromptTakesEffectWithNoPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v2 := strings.Replace(a.startOwn("61"), "\n  Look around\n", "\n  Look around the docs\n", 1)
	text, isErr := a.propose("61", map[string]any{"why": "Look at the docs\n\nThey hold the guide.", "task_spec": v2})
	if want := strings.Replace(ownTookEffect, "%d", "2", 1); isErr || text != want {
		t.Fatalf("error %v, %q, want %q", isErr, text, want)
	}
	v := a.wantOwn("61", 2, v2)
	if v.SavedBy != domain.BoxAgent || !strings.Contains(v.Note, "task 61") || !strings.Contains(v.Note, "Look at the docs") {
		t.Errorf("v2 saved by %s noted %q, want the agent, naming task 61 and the why", v.SavedBy, v.Note)
	}
	if asks := a.taskSpecAsks("61"); len(asks) != 0 {
		t.Errorf("a change with no more access opened asks %+v", asks)
	}
	if got := a.loadTask("61"); got.SpecVersion != 2 || got.State != domain.Running {
		t.Errorf("the task is %s at spec v%d, want it running at v2", got.State, got.SpecVersion)
	}
	if text, isErr := a.propose("61", map[string]any{"why": "Again", "task_spec": v2}); !isErr || !strings.Contains(text, "the same as v2") {
		t.Errorf("the same text again: error %v, %q, want it named the same as v2", isErr, text)
	}
}

func TestAnOwnPromptChangeOfATaskFromBeforeOwnSpecsTakesEffectOverItsRowsVersion(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	if text, isErr := a.propose("41", ownPromptEdit); isErr || text != strings.Replace(ownTookEffect, "%d", "2", 1) {
		t.Fatalf("error %v, %q", isErr, text)
	}
	if v, err := a.store().LatestTaskSpec(context.Background(), "task/41"); err != nil || v.N != 2 || !strings.Contains(v.Text, "Look twice") || v.SavedBy != domain.BoxAgent {
		t.Errorf("task/41 is v%d by %s (%v):\n%s\nwant v2 by the agent with the new prompt", v.N, v.SavedBy, err, v.Text)
	}
}

func TestAnOwnSpecChangeThatDropsAHostTakesEffectWithNoPerson(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	v1 := a.startOwn("61")
	if _, isErr := a.propose("61", map[string]any{"why": "Read both", "task_spec": ownHosts(v1, advisoryHost, "fonts.example.com")}); isErr {
		t.Fatal("the proposal was refused")
	}
	a.answerAsk("61", a.taskSpecAsks("61")[0].ID, domain.ApplyAnswer).has(t, http.StatusOK)
	v3 := ownHosts(v1, advisoryHost)
	text, isErr := a.propose("61", map[string]any{"why": "Fonts are not needed", "task_spec": v3})
	if want := strings.Replace(ownTookEffect, "%d", "3", 1); isErr || text != want {
		t.Fatalf("error %v, %q, want %q", isErr, text, want)
	}
	a.wantOwn("61", 3, v3)
	p := a.boxPolicy(tk, "61")
	if len(rulesFor(p, "fonts.example.com")) != 0 || len(rulesFor(p, advisoryHost)) != 1 {
		t.Errorf("after the drop the Box reaches fonts %+v and %s %+v, want the one kept host", rulesFor(p, "fonts.example.com"), advisoryHost, rulesFor(p, advisoryHost))
	}
	if got := a.loadTask("61"); got.SpecVersion != 3 {
		t.Errorf("the task is at spec v%d, want v3", got.SpecVersion)
	}
}

// proposesOwnOverV1 fails unless the agent of task 61 reads that its proposal of text waits for a person, and its own
// spec stays v1.
func (a *app) proposesOwnOverV1(v1, text string) {
	a.t.Helper()
	if got, isErr := a.propose("61", map[string]any{"why": "Reach more", "task_spec": text}); isErr || got != ownWaits {
		a.t.Fatalf("error %v, %q, want %q", isErr, got, ownWaits)
	}
	a.wantOwn("61", 1, v1)
	if asks := a.taskSpecAsks("61"); len(asks) != 1 || asks[0].TaskSpec == nil || asks[0].TaskSpec.Text != text {
		a.t.Errorf("asks %+v, want one holding the proposal", asks)
	}
}

func TestAnOwnSpecChangeThatAddsAHostWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	a.proposesOwnOverV1(v1, ownHosts(v1, advisoryHost))
}

func TestAnOwnSpecChangeThatAddsAGitHubGrantWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	a.proposesOwnOverV1(v1, strings.Replace(withDocs(t, v1), "Look around", "Look around the docs", 1))
}

func TestAnOwnSpecChangeOfTheHarnessWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	a.proposesOwnOverV1(v1, strings.Replace(v1, "prompt:", "harness: grok\nprompt:", 1))
}

func TestAnOwnSpecChangeOfTheModelWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	v1 := a.startOwn("61")
	v2 := strings.Replace(v1, "prompt:", "harness: grok\nprompt:", 1)
	if _, isErr := a.propose("61", map[string]any{"why": "Use grok", "task_spec": v2}); isErr {
		t.Fatal("the proposal was refused")
	}
	a.answerAsk("61", a.taskSpecAsks("61")[0].ID, domain.ApplyAnswer).has(t, http.StatusOK)
	v3 := strings.Replace(v2, "prompt:", "model: grok-4\nprompt:", 1)
	if got, isErr := a.propose("61", map[string]any{"why": "Use a bigger model", "task_spec": v3}); isErr || got == strings.Replace(ownTookEffect, "%d", "3", 1) {
		t.Fatalf("error %v, %q, want a proposal that waits for a person", isErr, got)
	}
	a.wantOwn("61", 2, v2)
}

func TestAChangeToASavedTaskAlwaysWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.seed(fromSavedSpec(seeded("45", 1, domain.Running, "Mia"), "pr-evidence"))
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	text, isErr := a.propose("45", map[string]any{"why": "Say more", "task_spec": strings.Replace(evidenceSpec, "Show evidence", "Show the evidence", 1)})
	if isErr || !strings.HasPrefix(text, "Proposed a change to saved task tasks/pr-evidence.yaml over v1.") {
		t.Fatalf("error %v, %q, want a proposal a person applies", isErr, text)
	}
	if v, err := a.store().LatestTaskSpec(context.Background(), "tasks/pr-evidence.yaml"); err != nil || v.N != 1 {
		t.Errorf("the saved task is v%d (%v), want v1 until a person applies", v.N, err)
	}
}

func TestAChangeThatTouchesSetupLinesWaitsForAPerson(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	ask := a.proposedSpec("41", "Run make setup", specV1+"setup: make setup\n")
	if ask.Answered || ask.Spec.Base != 1 {
		t.Fatalf("ask %+v, want an open proposal over v1", ask)
	}
	if task := a.loadTask("41"); task.State != domain.Waiting {
		t.Errorf("the task is %s, want it waiting on a person", task.State)
	}
}

func TestAnOwnPromptChangeOfATaskNobodyWhoDecidesStartedTakesEffectButMoreAccessIsRefused(t *testing.T) {
	t.Parallel()
	const nobody = "nobody can decide this yet, name a person who decides in why with an @ before their login\n"
	s := newSettingsRig(t)
	s.startOwnBy("31", domain.ServicePerson("nightly"))
	v1, err := s.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile("31"))
	if err != nil || v1.N != 1 {
		t.Fatalf("own spec of 31: %+v, %v", v1, err)
	}
	v2 := strings.Replace(v1.Text, "\n  Look around\n", "\n  Look around the docs\n", 1)
	text, isErr := s.taskProposes("31", map[string]any{"why": "Look at the docs\n\nThey hold the guide.", "task_spec": v2})
	if want := strings.Replace(ownTookEffect, "%d", "2", 1); isErr || text != want {
		t.Fatalf("a prompt change: error %v, %q, want %q", isErr, text, want)
	}
	s.wantOwn("31", 2, v2)
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("a change with no more access opened asks %+v", got)
	}
	if st := s.loadTask("31").State; st != domain.Running {
		t.Errorf("the task is %s, want it still running", st)
	}
	text, isErr = s.taskProposes("31", map[string]any{"why": "Read the news", "task_spec": ownHosts(v2, advisoryHost)})
	if !isErr || text != nobody {
		t.Errorf("more access: error %v, %q, want %q", isErr, text, nobody)
	}
	if got := s.asksOf("31"); len(got) != 0 {
		t.Errorf("the refused call kept %+v", got)
	}
}
