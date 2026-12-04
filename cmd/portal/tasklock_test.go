package main

import (
	"context"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestALockReadsTheHeadOnlyOfARepositoryTheTaskMayRead(t *testing.T) {
	own := domain.Repo{Host: "github.com", Path: "example-org/shop-app"}
	lib := domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	secret := domain.Repo{Host: "github.com", Path: "example-org/secret-lib"}
	task := domain.Task{ID: "41", Repo: own, Repos: []domain.TaskRepo{
		{Repo: own, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: lib, Actions: []domain.ForgeAction{domain.ForgeRead}}, {Repo: secret},
	}}
	l := domain.Lock{Repos: []domain.LockRepo{{Repo: own.String(), Commit: "a1"}, {Repo: lib.String()}, {Repo: secret.String()}}, Unknown: map[string]string{}}
	var asked []domain.Repo
	heads := func(_ context.Context, r domain.Repo) (domain.WarmHead, error) {
		asked = append(asked, r)
		return domain.WarmHead{Commit: "b2"}, nil
	}
	if err := fillHeads(context.Background(), task, &l, heads); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []domain.Repo{lib}) {
		t.Errorf("read the heads of %v, want shop-lib's alone", asked)
	}
	if l.Repos[1].Commit != "b2" || l.Repos[2].Commit != "" || l.Unknown[domain.CommitKey(secret.String())] == "" {
		t.Errorf("lock %+v, want shop-lib at b2 and secret-lib's commit unknown with why", l)
	}
}
