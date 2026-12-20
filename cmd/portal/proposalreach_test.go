package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// startOwnBy is startOwn for a task that by started.
func (a *app) startOwnBy(id string, by domain.Person) {
	a.t.Helper()
	svc := a.service()
	_, err := svc.StartByPerson(context.Background(), task.StartInput{
		ID: domain.TaskID(id), Repo: shopWeb, Prompt: "Look around", By: by,
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	for _, r := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := svc.Report(context.Background(), domain.TaskID(id), r); err != nil {
			a.t.Fatal(err)
		}
	}
}

func TestARepoSpecProposalOfATaskNobodyWhoDecidesStartedExpiresAndOneOfANamedStarterDoesNot(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com"; c.askExpiry = time.Hour })
	a.do(put("Mia", 0, accessDoc)).has(t, http.StatusOK)
	a.seed(seeded("51", 1, domain.Running, "Mia"), seeded("52", 2, domain.Running, string(domain.ServicePerson("nightly"))), seeded("53", 3, domain.Running, "agent"))
	if ask := a.proposedSpec("51", "s1", "Allow fonts.example.com", specFonts); !ask.Expires.IsZero() {
		t.Errorf("a proposal of a named starter's task expires at %v, want it open until decided", ask.Expires)
	}
	for _, id := range []string{"52", "53"} {
		if ask := a.proposedSpec(id, "s1", "Allow fonts.example.com", specFonts); ask.Expires.IsZero() {
			t.Errorf("a proposal of task %s, which no person who decides started, has no expiry", id)
		}
	}
}

func TestATaskSpecProposalOfATaskAServiceStartedExpiresAndOneOfANamedStarterDoesNot(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, defaultHome(), func(c *config) { c.askExpiry = time.Hour })
	githubRules(r)
	r.startOwnBy("61", "Mia")
	r.startOwnBy("62", domain.ServicePerson("nightly"))
	for id, expires := range map[string]bool{"61": false, "62": true} {
		v1, ok := r.store().LatestTaskSpec(context.Background(), domain.OwnSpecFile(domain.TaskID(id)))
		if ok != nil {
			t.Fatal(ok)
		}
		if text, isErr := r.propose(id, map[string]any{"why": "Read the docs", "task_spec": withDocs(t, v1.Text)}); isErr {
			t.Fatalf("task %s: the proposal was refused: %s", id, text)
		}
		asks := r.taskSpecAsks(id)
		if len(asks) != 1 {
			t.Fatalf("task %s: asks %+v, want one", id, asks)
		}
		got, err := r.store().Asks(context.Background(), domain.TaskID(id))
		if err != nil || len(got) != 1 || got[0].Expires.IsZero() == expires {
			t.Errorf("task %s: asks %+v (%v), want expiry set = %v", id, got, err, expires)
		}
	}
}
