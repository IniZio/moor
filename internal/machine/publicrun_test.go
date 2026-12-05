package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// specStore gives every task it loads a spec, one with no forge line, as a spec task's row does.
type specStore struct{ readStore }

func (s specStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.readStore.Load(ctx, id)
	t.Spec = &domain.Spec{Name: "Dependency check", File: "tasks/dependency-check.yaml"}
	return t, err
}

func TestTheRunRepositoryWithNoGrantGetsATreeOnlyWhenTheForgeServesItWithNoToken(t *testing.T) {
	for _, c := range []struct {
		name         string
		spec, public bool
	}{{"a public repository, free prompt", false, true}, {"a private repository, free prompt", false, false}, {"a public repository, spec", true, true}, {"a private repository, spec", true, false}} {
		t.Run(c.name, func(t *testing.T) { treeOnlyWhenPublic(t, c.spec, c.public) })
	}
}

// treeOnlyWhenPublic starts a task with no grant on acme/app, which the forge serves with no token when public.
func treeOnlyWhenPublic(t *testing.T, spec, public bool) {
	t.Helper()
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	var asked []domain.Repo
	r.h.c.cfg.Public = func(_ context.Context, repo domain.Repo) (bool, error) {
		asked = append(asked, repo)
		return public, nil
	}
	if spec {
		r.h.c.cfg.Store = specStore{r.h.c.cfg.Store.(readStore)}
	}
	r.startGranted()
	s := r.sentStart()
	if got := r.kept.TreeOf(appRepo); got != public || len(s.Repos) != map[bool]int{true: 1, false: 0}[public] {
		t.Fatalf("the record gives acme/app a tree %v and the start sends %+v, want a tree only when the forge serves it", got, s.Repos)
	}
	if len(asked) != 1 || asked[0] != appRepo {
		t.Fatalf("the forge was asked about %v, want acme/app once", asked)
	}
	if got := r.load("t1").State; got != domain.Running {
		t.Fatalf("the task is %s, want running", got)
	}
}

func TestANamedRepositoryWithNoGrantIsNotAskedOfTheForge(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	var asked []domain.Repo
	r.h.c.cfg.Public = func(_ context.Context, repo domain.Repo) (bool, error) {
		asked = append(asked, repo)
		return true, nil
	}
	r.startGranted(".")
	if len(asked) != 0 || !r.kept.TreeOf(appRepo) {
		t.Fatalf("with a read granted the forge was asked about %v and the tree is %v, want no ask and a tree", asked, r.kept.TreeOf(appRepo))
	}
}
