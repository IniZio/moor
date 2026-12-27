package domain_test

import (
	"errors"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestToolLineRunsFromTheWorkTreeAndKeepsTheRunLineAsIs(t *testing.T) {
	t.Parallel()
	run := "a \"b\" 'c' $(d)"
	for dir, want := range map[string]string{
		"":     "cd '/workspace' && " + run,
		"site": "cd '/workspace/site' && " + run,
		"it's": "cd '/workspace/it'\\''s' && " + run,
	} {
		if got := domain.ToolLine(dir, domain.Tool{Name: "w", Run: run}); got != want {
			t.Errorf("ToolLine(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestToolNotStartedIsTheNoteAPersonReads(t *testing.T) {
	t.Parallel()
	got := domain.ToolNotStarted("wiki", "bash: line 1: \x1b[31mopenwiki\x1b[0m: command not found.\nmore")
	want := "tool not started: The declared tool wiki did not start: bash: line 1: openwiki: command not found. The agent runs without it."
	if got != want {
		t.Errorf("note %q, want %q", got, want)
	}
}

func TestToolVariablesAreReservedFromTheSettings(t *testing.T) {
	t.Parallel()
	for _, name := range []string{domain.ToolEnv, domain.ToolRunEnv, domain.ToolBoxOnly} {
		if _, err := domain.ParseEnvName(name); !errors.Is(err, domain.ErrBadSettings) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
}
