package yamlfile_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

func TestParseRepoSpecToolsTakesOneServerWithAPlainRunLine(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ text, want string }{
		"one server":   {"tools:\n  - name: wiki\n    run: openwiki mcp --host claude\n", ""},
		"desk words":   {"tools:\n  - name: dropbox\n    run: publish x && box start\n", ""},
		"two servers":  {"tools:\n  - name: a\n    run: a\n  - name: b\n    run: b\n", "line 4: a repository declares one tool server at most, so remove this second one"},
		"upper case":   {"tools:\n  - name: Wiki\n    run: a\n", "tool name \"Wiki\" is lower-case letters, digits and hyphens"},
		"leading dash": {"tools:\n  - name: -w\n    run: a\n", "tool name \"-w\""},
		"moor":         {"tools:\n  - name: moor\n    run: a\n", "tool name moor is moor's own tools"},
		"newline":      {"tools:\n  - name: w\n    run: \"a\\nb\"\n", "the run line of tool w is one line"},
		"too long":     {"tools:\n  - name: w\n    run: " + strings.Repeat("x", domain.MaxToolRun+1) + "\n", "is over 1000 bytes"},
		"blank run":    {"tools:\n  - name: w\n    run: \" \"\n", "tool w needs a run line"},
		"no run":       {"tools:\n  - name: w\n", "missing required key \"run\""},
		"unknown key":  {"tools:\n  - name: w\n    run: a\n    env: {A: b}\n", "unknown key \"env\" in a tool, which has name, run"},
		"not a list":   {"tools: {name: w, run: a}\n", "tools must be a list"},
		"run not text": {"tools:\n  - name: w\n    run: [a]\n", "the tool's run line must be text"},
	} {
		_, err := yamlfile.ParseRepoSpec([]byte(c.text))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestParseRepoSpecExampleDeclaresATool(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/example-repo-spec.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := yamlfile.ParseRepoSpec(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.Tool{{Name: "wiki", Run: "openwiki mcp --host claude"}}; !reflect.DeepEqual(s.Tools, want) {
		t.Errorf("tools %+v, want %+v", s.Tools, want)
	}
}

func TestParseRepoSpecToolsKeepsTheRunLineByteForByte(t *testing.T) {
	t.Parallel()
	run := "echo \"a\" 'b' \\ $(touch /tmp/pwned) `touch /tmp/pwned`; touch /tmp/pwned"
	text := "tools:\n  - name: q\n    run: '" + strings.ReplaceAll(run, "'", "''") + "'\n"
	s, err := yamlfile.ParseRepoSpec([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.Tool{{Name: "q", Run: run}}; !reflect.DeepEqual(s.Tools, want) {
		t.Errorf("tools %q, want %q", s.Tools, want)
	}
}
