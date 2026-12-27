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
	got := domain.ToolNotStarted("wiki", "bash: line 1: openwiki: command not found.\nmore")
	want := "tool not started: The declared tool wiki did not start: bash: line 1: openwiki: command not found. The agent runs without it."
	if got != want {
		t.Errorf("note %q, want %q", got, want)
	}
}

func TestToolsTouchedSeesOnlyTheToolsKey(t *testing.T) {
	t.Parallel()
	same, add := domain.DiffSame, domain.DiffAdded
	for name, c := range map[string]struct {
		diff []domain.DiffLine
		want bool
	}{
		"added tools": {[]domain.DiffLine{{Kind: same, Text: "setup: make"}, {Kind: add, Text: "tools:"}, {Kind: add, Text: "  - name: w"}}, true},
		"changed run": {[]domain.DiffLine{{Kind: same, Text: "tools:"}, {Kind: same, Text: "  - name: w"}, {Kind: add, Text: "    run: b"}}, true},
		"other key":   {[]domain.DiffLine{{Kind: same, Text: "tools:"}, {Kind: same, Text: "  - name: w"}, {Kind: add, Text: "setup: b"}}, false},
		"no change":   {[]domain.DiffLine{{Kind: same, Text: "tools:"}, {Kind: same, Text: "  - name: w"}}, false},
	} {
		if got := domain.ToolsTouched(c.diff); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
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
