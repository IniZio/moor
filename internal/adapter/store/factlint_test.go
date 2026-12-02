package store

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHomeKeepsTheCommitOfItsFirstFactLint(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	home, other := domain.Repo{Host: "github.com", Path: "acme/home"}, domain.Repo{Host: "github.com", Path: "acme/other"}
	for _, c := range []domain.Commit{"c1", "c2"} {
		if got, err := s.FactLintBase(ctx, home, c); err != nil || got != "c1" {
			t.Fatalf("at %s the base is %q, %v, want c1", c, got, err)
		}
	}
	if got, err := s.FactLintBase(ctx, other, "c9"); err != nil || got != "c9" {
		t.Fatalf("another home's base is %q, %v", got, err)
	}
}
