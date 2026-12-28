package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
)

// errRawFault holds an internal address and a path, as a store, network or git fault does.
var errRawFault = errors.New("dial tcp 10.1.2.3:5432: connect: connection refused; open /var/lib/moor/x")

// lockAndPinShown is what a task's lock and a pinned skill say when reading lib's head and the pin's token fail with err.
func lockAndPinShown(err error) map[string]string {
	lib := domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
	task := domain.Task{ID: "41", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-app"}, Repos: []domain.TaskRepo{{Repo: lib, Actions: []domain.ForgeAction{domain.ForgeRead}}}}
	l := domain.Lock{Repos: []domain.LockRepo{{Repo: lib.String()}}, Unknown: map[string]string{}}
	fillHeads(context.Background(), task, &l, func(context.Context, domain.Repo) (domain.WarmHead, error) { return domain.WarmHead{}, err })
	h := &homeRepo{log: slog.Default(), token: func(context.Context, domain.Repo) (string, error) { return "", err }}
	pin := skillpack.Pin{Repo: "github.com/example-org/skills", Commit: "abc1234", Path: "skills/lint", Name: "lint"}
	pack, _ := h.pin(context.Background(), skillpack.Pack{}, domain.Repo{Host: "github.com", Path: "example-org/skills"}, pin)
	return map[string]string{"lock": l.Unknown[domain.CommitKey(lib.String())], "pin": pack.Problem}
}

func TestALockAndAPinSayAFaultInMoorsWordsAndARefusalInItsOwn(t *testing.T) {
	t.Parallel()
	for site, got := range lockAndPinShown(errRawFault) {
		if strings.Contains(got, "10.1.2.3") || strings.Contains(got, "/var/lib/moor") || !strings.Contains(got, "could not reach") {
			t.Errorf("%s: a fault reads %q, want moor's words and no address", site, got)
		}
	}
	refused := &domain.RefusedError{Reason: "the GitHub App is not installed on example-org"}
	for site, got := range lockAndPinShown(refused) {
		if !strings.Contains(got, refused.Reason) {
			t.Errorf("%s: a refusal reads %q, want its words", site, got)
		}
	}
}
