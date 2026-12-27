package shadowforge_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// noChecks is gh 2.102.0's pr checks of a pull request with no checks, recorded against a local server that answers
// as GitHub does, from testdata/gh-2.102.0-pr-checks-none.json.
type noChecks struct {
	Stderr string `json:"stderr"`
	Exit   int    `json:"exit"`
}

func recordedNoChecks(t *testing.T) noChecks {
	t.Helper()
	b, err := os.ReadFile("testdata/gh-2.102.0-pr-checks-none.json")
	if err != nil {
		t.Fatal(err)
	}
	var n noChecks
	if err := json.Unmarshal(b, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A Try's pull request ran no checks, so gh pr checks says what it says of a pull request on GitHub with none.
func TestGHPrChecksOfAShadowPullRequestReportsNoChecks(t *testing.T) {
	want := recordedNoChecks(t)
	g := newGHTry(t)
	g.mustGH(t, "pr", "create", "--head", "try/fix", "--base", "main", "--title", "Fix the shop", "--body", "Adds fix.txt")
	out, err := g.gh(t, "pr", "checks", "42")
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	wantOut := strings.TrimSpace(strings.Replace(want.Stderr, "fix/shop", "try/fix", 1))
	if out != wantOut || code != want.Exit {
		t.Errorf("gh pr checks 42 printed %q and exited %d, want %q and %d as GitHub gives a pull request with no checks", out, code, wantOut, want.Exit)
	}
}

// Only a pull request this Try opened is answered by node id. Another task's shadow id and a made-up one go to the real
// API, as a real id does.
func TestAShadowNodeIDThisTryDidNotOpenGoesToTheRealAPI(t *testing.T) {
	g := newGHTry(t)
	g.mustGH(t, "pr", "create", "--head", "try/fix", "--base", "main", "--title", "Fix the shop", "--body", "Adds fix.txt")
	for _, id := range []string{"SHADOW_PR_7", "SHADOW_PR_x", "PR_7"} {
		before := len(g.api.seen())
		out, _ := g.gh(t, "api", "graphql", "-f", `query={node(id: "`+id+`") { id }}`)
		if strings.Contains(out, `"id":"`+id) {
			t.Errorf("node %s was answered: %s", id, out)
		}
		if seen := strings.Join(g.api.seen()[before:], "\n"); !strings.Contains(seen, id) {
			t.Errorf("node %s never reached the real API, which saw %q", id, seen)
		}
	}
}
