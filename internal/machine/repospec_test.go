package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func firstStartLock(t *testing.T, spec func(context.Context, domain.Repo) (domain.SettingsVersion, error)) domain.Lock {
	t.Helper()
	k := newKeepRig(t)
	svc := task.New(k.mem, k.clock, task.Config{})
	var locked domain.Lock
	k.h.c.cfg.RepoSpec = spec
	k.h.c.cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) {
		locked = l
		return &l, nil
	}
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	ctx := context.Background()
	repo := domain.Repo{Host: "forge.example", Path: "acme/app"}
	if _, err := svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: repo, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	return locked
}

func TestAFirstStartLocksTheRepositorysSpecVersionAndSha(t *testing.T) {
	var asked domain.Repo
	got := firstStartLock(t, func(_ context.Context, r domain.Repo) (domain.SettingsVersion, error) {
		asked = r
		return domain.SettingsVersion{N: 3, Text: "setup: make\n"}, nil
	})
	if want := "v3 " + domain.TextSum("setup: make\n"); got.RepoSpec != want || asked.Path != "acme/app" {
		t.Fatalf("lock repo spec %q for %v, want %q for acme/app", got.RepoSpec, asked, want)
	}
}

func TestAFirstStartOfARepositoryWithNoSpecLocksNone(t *testing.T) {
	for _, err := range []error{domain.ErrNotFound, errors.New("store down")} {
		got := firstStartLock(t, func(context.Context, domain.Repo) (domain.SettingsVersion, error) {
			return domain.SettingsVersion{}, err
		})
		if got.RepoSpec != "" {
			t.Fatalf("with %v the lock has repo spec %q, want none", err, got.RepoSpec)
		}
	}
}
