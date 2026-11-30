package warm_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/warm"
)

type noList struct{}

func (noList) Allowed(context.Context) ([]domain.Repo, error) {
	return nil, fmt.Errorf("%w: the settings hold no GitHub App", domain.ErrNoRepositoryList)
}

func TestAPortalWithNoRepositoryListYetSweepsNothingAndWarnsOfNothing(t *testing.T) {
	r := newRig(t)
	var logs bytes.Buffer
	svc := warm.New(warm.Config{Store: r.mem, Forge: r.forge, Home: r.home, Allowed: noList{}, Clock: r.clock, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	svc.Start(t.Context())
	svc.Pushed(shop, "main")
	svc.Wait()
	if err := svc.Sweep(t.Context()); err != nil {
		t.Errorf("sweep: %v", err)
	}
	if logs.Len() != 0 {
		t.Errorf("the log holds: %s", logs.String())
	}
}
