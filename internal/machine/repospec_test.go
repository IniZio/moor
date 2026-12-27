package machine

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

func firstStartLock(t *testing.T, spec func(context.Context, domain.Repo) (domain.SettingsVersion, error)) domain.Lock {
	t.Helper()
	return firstStartLockWith(t, func(h *holding) {
		h.c.cfg.RepoSpec = func(ctx context.Context, s domain.SettingsRepo) (domain.SettingsVersion, error) {
			r, _ := s.Repo()
			return spec(ctx, r)
		}
	})
}

func firstStartLockWith(t *testing.T, set func(*holding)) domain.Lock {
	t.Helper()
	l := firstStartLockOrNone(t, set)
	if l == nil {
		t.Fatal("the first start kept no lock")
	}
	return *l
}

// firstStartLockOrNone is the lock the first start of a prompt task keeps, nil when it keeps none.
func firstStartLockOrNone(t *testing.T, set func(*holding)) *domain.Lock {
	t.Helper()
	k := newKeepRig(t)
	svc := task.New(k.mem, k.clock, task.Config{})
	var locked *domain.Lock
	set(k.h)
	k.h.c.cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) {
		locked = &l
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

func TestAFirstStartLocksTheTasksOwnSpecVersionAndSha(t *testing.T) {
	var asked domain.Task
	got := firstStartLockWith(t, func(h *holding) {
		h.c.cfg.TaskSpec = func(_ context.Context, tk domain.Task) (domain.SettingsVersion, error) {
			asked = tk
			return domain.SettingsVersion{N: 1, Text: "name: p\n"}, nil
		}
	})
	if want := "v1 " + domain.TextSum("name: p\n"); got.Spec != want || asked.ID != "t1" || asked.SpecVersion != 1 {
		t.Fatalf("lock spec %q for %+v, want %q for t1 at version 1", got.Spec, asked, want)
	}
}

func TestAFirstStartOfATaskWithNoStoredSpecLocksNone(t *testing.T) {
	got := firstStartLockWith(t, func(h *holding) {
		h.c.cfg.TaskSpec = func(context.Context, domain.Task) (domain.SettingsVersion, error) {
			return domain.SettingsVersion{}, nil
		}
	})
	if got.Spec != "" {
		t.Fatalf("the lock has spec %q, want none", got.Spec)
	}
}

func TestAFailedReadOfTheTasksOwnSpecHoldsTheFirstStartBackWithTheReason(t *testing.T) {
	for _, err := range []error{domain.ErrNotFound, errors.New("store down")} {
		var logs bytes.Buffer
		got := firstStartLockOrNone(t, func(h *holding) {
			h.log = slog.New(slog.NewTextHandler(&logs, nil))
			h.c.cfg.TaskSpec = func(context.Context, domain.Task) (domain.SettingsVersion, error) {
				return domain.SettingsVersion{}, err
			}
		})
		if got != nil || !strings.Contains(logs.String(), err.Error()) {
			t.Errorf("with %v the start kept lock %+v and logged %q, want no lock and the reason", err, got, logs.String())
		}
	}
}
