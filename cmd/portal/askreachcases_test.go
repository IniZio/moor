package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// refusalKept waits until the portal keeps a refusal the task's proxy reported, which it sends beside its answer.
func (a *app) refusalKept(id string) {
	a.t.Helper()
	for began := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if got, err := a.store().BlockedRequests(context.Background(), domain.TaskID(id)); err != nil || len(got) > 0 {
			return
		}
		if time.Since(began) > 10*time.Second {
			a.t.Fatal("the portal kept no refusal of the proxy")
		}
	}
}

// applied proposes text for task id, has a person apply it, and gives the sentence the agent is typed.
func (a *app) applied(id, text string) string {
	a.t.Helper()
	if reply, isErr := a.propose(id, map[string]any{"why": "Change access", "task_spec": text}); isErr {
		a.t.Fatalf("the proposal was refused: %s", reply)
	}
	var ask int64
	for _, x := range a.taskSpecAsks(id) {
		if x.Answer == "" {
			ask = x.ID
		}
	}
	a.answerAsk(id, ask, "Apply").has(a.t, http.StatusOK, `"answer":"Apply"`)
	return strings.TrimPrefix(a.answerOf(id, ask), fmt.Sprintf("moor answer to ask %d: ", ask))
}

// reachesSoon waits until the proxy reaches target or refuses it, as want says, within what a second or two allows.
func reachesSoon(t *testing.T, client *http.Client, target string, want bool) {
	t.Helper()
	for began := time.Now(); reaches(t, client, target) != want; time.Sleep(50 * time.Millisecond) {
		if time.Since(began) > domain.PolicyPoll+3*time.Second {
			t.Fatalf("the proxy reaches %s is %v after %s, want %v", target, !want, time.Since(began), want)
		}
	}
}

// A host the task spec drops that an organisation rule still allows stays reached, and the agent is told so with no
// retry: the text alone said "can no longer reach" and "retry the request".
func TestAHostTheSpecDropsThatARuleStillAllowsIsSaidReachedWithNoRetry(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	host := upstreamHost(t)
	a.do(put("Mia", 1, accessDoc+"  upstream:\n    hosts: [\""+host+"\"]\n    allow: [\"GET /**\"]\n")).has(t, http.StatusOK)
	v1 := a.startOwn("61")
	client := a.boxProxy("61")
	a.applied("61", withHosts(v1, host))
	got := a.applied("61", v1)
	want := "Applied: v3 of this task's stored prompt is saved, and the saved text no longer lists " + host + ", but another rule still lets this run reach it."
	if got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
	time.Sleep(2 * domain.PolicyPoll)
	if !reaches(t, client, "http://"+host+"/news") {
		t.Errorf("the proxy refuses %s once it read v3, want the organisation rule to let it through", host)
	}
}

// A host the task spec drops that nothing else allows is said lost, with no retry, and the proxy refuses it.
func TestAHostTheSpecDropsThatNothingAllowsIsSaidLostWithNoRetry(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	host := upstreamHost(t)
	v1 := a.startOwn("61")
	client := a.boxProxy("61")
	a.applied("61", withHosts(v1, host))
	reachesSoon(t, client, "http://"+host+"/news", true)
	got := a.applied("61", v1)
	want := "Applied: v3 of this task's stored prompt is saved, and the saved text no longer lists " + host + ", so this run can no longer reach it."
	if got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
	reachesSoon(t, client, "http://"+host+"/news", false)
}

// A hosts line narrowed to fewer requests says what the run still reaches and what it lost, never "can now reach".
func TestANarrowedHostsLineSaysWhatTheRunKeepsAndLosesNeverNowReaches(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	host := upstreamHost(t)
	v1 := a.startOwn("61")
	client := a.boxProxy("61")
	a.applied("61", withHosts(v1, host))
	narrow := strings.Replace(v1, "permissions:\n", "permissions:\n  hosts:\n    - \""+host+"\": [\"GET /news\"]\n", 1)
	got := a.applied("61", narrow)
	want := "Applied: v3 of this task's stored prompt is saved, and this run could already reach " + host + ": GET /news. " +
		"This run can no longer reach " + host + ": GET|HEAD /**."
	if got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
	reachesSoon(t, client, "http://"+host+"/other", false)
	reachesSoon(t, client, "http://"+host+"/news", true)
}

// runHoldingDocs seeds task 45, run from the saved task pr-evidence, holding read on docs-site that its text does not grant.
func runHoldingDocs(t *testing.T) *app {
	t.Helper()
	a, _ := accessApp(t)
	run := seeded("45", 5, domain.Running, "Kim")
	run.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: docsSite, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	a.runsFromSavedEvidence(run)
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	return a
}

// A GitHub grant the run holds already is said held, never "changes no access".
func TestAGrantTheRunHoldsAlreadyIsSaidHeldNeverNoAccess(t *testing.T) {
	t.Parallel()
	a := runHoldingDocs(t)
	got := a.applied("45", withDocs(t, evidenceSpec))
	want := "Applied: v2 of saved task " + savedEvidence + " is saved, and this run already has read on example-org/docs-site."
	if got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
}

// With a prompt change beside it, a grant the run holds is said held, and the agent is never told to propose a
// permissions line, which it just did.
func TestAGrantTheRunHoldsWithAPromptChangeNeverAsksForAPermissionsLine(t *testing.T) {
	t.Parallel()
	a := runHoldingDocs(t)
	got := a.applied("45", strings.Replace(withDocs(t, evidenceSpec), "Show evidence for", "Show the evidence for", 1))
	want := "Applied: v2 of saved task " + savedEvidence + " is saved, and this run already has read on example-org/docs-site. Its other changes reach later runs only."
	if got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
}
