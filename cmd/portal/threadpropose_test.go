package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
)

// A thread's task, which has no repository of its own, proposes no repo_spec: the call is refused with the targets that
// work and keeps no ask. A task on a repository proposes its settings as before.
func TestAThreadsTaskIsRefusedARepoSpecProposalInOneSentence(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	thread := seeded("61", 1, domain.Running, "Mia")
	thread.Repo = teamHome
	thread.Repos = []domain.TaskRepo{{Repo: teamHome}, {Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	thread.OwnsNoRepo = true
	web := seeded("62", 2, domain.Running, "Mia")
	web.Repos = []domain.TaskRepo{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	a.seed(thread, web)
	svc, db := a.tasks()
	box, err := secretbox.New(a.key)
	if err != nil {
		t.Fatal(err)
	}
	org := settings.New(db, yamlParser{}, box, systemClock{}, nil)
	ak := asks{tokens: newTokens(a.key), db: db, tasks: svc, repoSpecs: repospec.New(db, repoSpecParser{}, systemClock{}, org, nil, ""), homeRepo: teamHome}
	in := domain.Ask{Key: "k1", Kind: domain.AskPropose, Text: "Add a setup command", Spec: &domain.SpecChange{Text: "setup: make setup\n"}}
	_, err = ak.Propose(context.Background(), "61", a.taskToken("61"), in, nil)
	if !errors.Is(err, domain.ErrRefused) || err.Error() != "transition refused: "+domain.NoRepoSpecHere {
		t.Errorf("a thread's repo_spec proposal: %v, want %q", err, domain.NoRepoSpecHere)
	}
	if got := a.asksOf("61"); len(got) != 0 {
		t.Errorf("the refused proposal kept %+v", got)
	}
	if _, err := ak.Propose(context.Background(), "62", a.taskToken("62"), in, nil); err != nil {
		t.Errorf("a task on shop-web proposing its settings: %v, want it kept", err)
	}
	if got := a.asksOf("62"); len(got) != 1 {
		t.Errorf("a task on shop-web kept %d asks, want 1", len(got))
	}
}
