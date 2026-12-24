package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oauth2-proxy/mockoidc"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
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
	a.do(get("Mia", "/tasks/51")).has(t, http.StatusOK)
	if ask := a.proposedSpec("51", "Allow fonts.example.com", specFonts); !ask.Expires.IsZero() {
		t.Errorf("a proposal of a named starter's task expires at %v, want it open until decided", ask.Expires)
	}
	for _, id := range []string{"52", "53"} {
		if ask := a.proposedSpec(id, "Allow fonts.example.com\n\nAsk @Mia", specFonts); ask.Expires.IsZero() {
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
	setLevel(r.app, "Mia", domain.RepoScope(shopWeb), "all")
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

func TestASavedTaskProposalOfATaskAServiceStartedWaitsInTheInboxOfAWatcherWhoDecides(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	run := fromSavedSpec(seeded("46", 1, domain.Running, ""), "pr-evidence")
	run.StartedBy = domain.ServicePerson("agent")
	a.seed(run)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	setLevel(a, "Mia", domain.SpecScope("pr-evidence"), "all")
	if text, isErr := a.propose("46", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, evidenceSpec)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(1), "Read the docs", `name="pick" value="Apply"`, `name="pick" value="Drop"`)
	a.do(get("Mia", "/tasks/46")).has(t, http.StatusOK, "to: Mia (watching this saved task)", `data-answer="Apply"`, `data-answer="Drop"`)
}

func TestAWatchMadeBehindTheSignInProxyBringsASavedTaskProposalToTheInboxAfterOIDCSignIn(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	h := newAppOn(t, dsn, withPublicURL)
	h.do(put(miaByProxy, 0, accessDoc)).has(t, http.StatusOK)
	run := fromSavedSpec(seeded("47", 1, domain.Running, ""), "pr-evidence")
	run.StartedBy = domain.ServicePerson("agent")
	h.seed(run)
	if _, err := h.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: "tasks/pr-evidence.yaml", Text: evidenceSpec, By: miaByProxy}); err != nil {
		t.Fatal(err)
	}
	setLevel(h, miaByProxy, domain.SpecScope("pr-evidence"), "all")
	h.close()
	a, m, _ := oidcPortalOn(t, dsn)
	m.QueueUser(&mockoidc.MockUser{Subject: "u1", Email: "mia@example.com", EmailVerified: true})
	b := newBrowser(t, a)
	b.do(http.MethodGet, b.approve(b.toProvider("/").String()))
	if text, isErr := a.propose("47", map[string]any{"why": "Read the docs", "task_spec": withDocs(t, evidenceSpec)}); isErr {
		t.Fatalf("the proposal was refused: %s", text)
	}
	page := b.do(http.MethodGet, "/tasks/47").Body.String()
	inbox := b.do(http.MethodGet, "/inbox").Body.String()
	for _, want := range []string{"to: mia (watching this saved task)", `data-answer="Apply"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("the task page lacks %q", want)
		}
	}
	if !strings.Contains(inbox, waiting(1)) || !strings.Contains(inbox, "Read the docs") {
		at := strings.Index(inbox, "n-waiting")
		t.Fatalf("the task page names mia as a watcher with Apply, yet her Inbox does not list the proposal: %s", inbox[max(0, at-40):min(len(inbox), at+60)])
	}
}
