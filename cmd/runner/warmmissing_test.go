package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestABoxStartFromAWarmStateTheHostLacksIsAnsweredAsMissing(t *testing.T) {
	g, s, start, stop := savingTask(t)
	defer stop()
	g.host.mu.Lock()
	g.host.upErr = fmt.Errorf("docker: %w: k1: exit status 1", domain.ErrWarmMissing)
	g.host.mu.Unlock()
	start.Warm = &wire.WarmState{Key: "k1", Image: "moor-warm:k1", Volume: "moor-warm-k1"}
	if _, err := askBox(g, s, start); !errors.Is(err, &wire.Error{Code: wire.CodeWarmMissing}) {
		t.Fatalf("the start answered %v, want %s", err, wire.CodeWarmMissing)
	}
	g.host.mu.Lock()
	g.host.upErr = errors.New("docker: the Box would not start")
	g.host.mu.Unlock()
	if _, err := askBox(g, s, start); !errors.Is(err, &wire.Error{Code: wire.CodeInternal}) {
		t.Fatalf("another failure answered %v, want %s", err, wire.CodeInternal)
	}
}
