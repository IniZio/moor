package main

import (
	"context"
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

func TestALazyStartIsAdmittedOnlyOnceItsReadSetIsWorkedOut(t *testing.T) {
	t.Parallel()
	admit := admitReads(newReadSets(stubForge{fail: errors.New("dial tcp: connection refused")}, nil, nil))
	var refused *machine.RefusedStart
	if err := admit(context.Background(), domain.Task{ID: "t1", Repo: shopWeb}); !errors.As(err, &refused) ||
		refused.Reason != "the submodules example-org/shop-web declares on its default branch could not be read from GitHub: read the default branch head: dial tcp: connection refused" {
		t.Fatalf("the start got %v", err)
	}
	ok := admitReads(newReadSets(stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": ""}}, nil, nil))
	if err := ok(context.Background(), domain.Task{ID: "t1", Repo: shopWeb}); err != nil {
		t.Fatalf("a readable forge refused the start: %v", err)
	}
}
