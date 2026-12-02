package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheHostReadsTheClaudeTranscriptsOfTheDeskSessionAndItsSubagents(t *testing.T) {
	h, prefix := realHost(t)
	g := rigWithin(t, 3*time.Minute)
	s, stop := g.start(h, h.connect)
	defer stop()
	lines := watch(t, g.ctx, s)
	if err := call(g.ctx, s, wire.KindTaskStart, h.start, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live in the desk", sessionIs("t1", "live"))
	ctx := context.Background()
	if u, err := h.Usage(ctx, "t1", "claude"); err != nil || u == nil || *u != (domain.Usage{}) {
		t.Fatalf("a desk with no transcript gave %+v, %v, want nothing spent", u, err)
	}
	fixture, err := os.ReadFile("../../internal/adapter/transcript/testdata/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	main, sub, _ := strings.Cut(string(fixture), "\n"+`{"type":"assistant","uuid"`)
	sub = `{"type":"assistant","uuid"` + sub
	deskWrite(t, prefix+"-t1-desk", map[string]string{"s1.jsonl": main + "\n", "s1/subagents/a1.jsonl": sub})
	got, err := h.Usage(ctx, "t1", "claude")
	if want := (domain.Usage{Steps: 4, Tokens: 3907, Model: "claude-sonnet-5-1"}); err != nil || got == nil || *got != want {
		t.Errorf("usage %+v, %v, want %+v", got, err, want)
	}
	if got, err := h.Usage(ctx, "t1", "grok"); err != nil || got != nil {
		t.Errorf("grok's usage %+v, %v, want none: no reader reads its transcript", got, err)
	}
}

// deskWrite writes each file below the desk user's claude projects folder.
func deskWrite(t *testing.T, desk string, files map[string]string) {
	t.Helper()
	put := `mkdir -p "$HOME/.claude/projects/-workspace/s1/subagents" && cat > "$HOME/.claude/projects/-workspace/$1"`
	for name, text := range files {
		cmd := exec.Command("docker", "exec", "-i", desk, "sh", "-c", put, "sh", name)
		cmd.Stdin = strings.NewReader(text)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("write %s in the desk: %v: %s", name, err, out)
		}
	}
}
