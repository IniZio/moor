package store

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const proposedOwn = "name: p\non:\n  workflow_dispatch:\npermissions:\n  forge:\n    \".\": [read]\n    \"example-org/docs\": [read]\nprompt: p\n"

func TestATaskSpecProposalReadsBackWithItsFileAndLeavesTheRepositorySpecColumnsEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	task := mustCreate(t, s, newTask("a", "r1"))
	in := domain.Ask{
		Task: task.ID, Key: "k1", Kind: domain.AskPropose, Text: "Read the docs", Change: "/tasks/a",
		Spec: &domain.SpecChange{File: "task/a", Base: 1, Text: proposedOwn},
	}
	got, err := s.AddAsk(ctx, in)
	if err != nil || got.Spec == nil || *got.Spec != *in.Spec || got.Change != "/tasks/a" {
		t.Fatalf("ask %+v (%v), want the task spec change back", got, err)
	}
	// An older build reads only the repository spec columns, so it never applies this one to the repository's spec.
	if n := count(t, s, "SELECT count(*) FROM asks WHERE call_key = 'k1' AND repo_spec_base IS NULL AND repo_spec_text IS NULL"); n != 1 {
		t.Errorf("%d rows with empty repository spec columns, want 1", n)
	}
	if _, err := s.db.Exec(ctx, "INSERT INTO asks (task_id, call_key, kind, text, options, branch, change, repo_spec_base, repo_spec_text, expires_at, delivery) "+
		"VALUES ('a', 'old', 'propose', 'Allow fonts', '[]', '', '', 2, 'hosts: [x]', NULL, '')"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Asks(ctx, "a")
	if err != nil || len(list) != 2 || list[1].Spec == nil || list[1].Spec.File != "" || list[1].Spec.Base != 2 {
		t.Fatalf("asks %+v (%v), want an older build's proposal read as the repository spec's", list, err)
	}
}

func TestALaterOwnSpecVersionIsWrittenWithItsTaskOnItsBaseOrNotAtAll(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	if err := createWithSpec(s, newTask("a", "r1")); err != nil {
		t.Fatal(err)
	}
	task, err := s.Load(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	docs := domain.Repo{Host: "forge.example", Path: "acme/docs"}
	task.SpecVersion, task.Repos = 2, []domain.TaskRepo{{Repo: docs, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	spec := &domain.TaskSpecWrite{File: "task/a", Base: 1, Text: proposedOwn, Note: "Read the docs", By: "mia", At: specAt}
	if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Spec: spec}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(ctx, "a")
	if err != nil || got.SpecVersion != 2 || len(got.Repos) != 1 || got.Repos[0].Repo != docs {
		t.Fatalf("task %+v (%v), want spec v2 and the docs grant", got, err)
	}
	if v, err := s.TaskSpecAt(ctx, "task/a", 2); err != nil || v.Text != proposedOwn || v.Note != "Read the docs" {
		t.Fatalf("spec v2 %+v, %v", v, err)
	}
	got.SpecVersion, got.Repos = 3, nil
	if _, err := s.Save(ctx, domain.TaskWrite{Task: got, Spec: spec}); !errors.Is(err, domain.ErrStaleSettings) {
		t.Fatalf("a second write on base 1: %v, want stale", err)
	}
	if after, err := s.Load(ctx, "a"); err != nil || after.SpecVersion != 2 || len(after.Repos) != 1 {
		t.Errorf("after a stale write the task is %+v (%v), want it unchanged", after, err)
	}
}

func TestAProposalKeepsTheDocumentItChangesInDoc(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	task := mustCreate(t, s, newTask("a", "r1"))
	for _, in := range []domain.Ask{
		{Task: task.ID, Key: "own", Kind: domain.AskPropose, Text: "Read the docs", Spec: &domain.SpecChange{File: "task/a", Base: 1, Text: proposedOwn}},
		{Task: task.ID, Key: "repo", Kind: domain.AskPropose, Text: "Allow fonts", Spec: &domain.SpecChange{Base: 2, Text: "hosts: [x]\n"}},
	} {
		if got, err := s.AddAsk(ctx, in); err != nil || got.Spec == nil || *got.Spec != *in.Spec {
			t.Fatalf("ask %+v (%v), want %+v back", got, err, in.Spec)
		}
	}
	if n := count(t, s, "SELECT count(*) FROM asks WHERE (call_key, doc, doc_base) IN (('own', 'task/a', 1), ('repo', 'repo_spec', 2))"); n != 2 {
		t.Errorf("%d proposals hold their document in doc, want 2", n)
	}
}
