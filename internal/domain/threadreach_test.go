package domain_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func edits(keys ...string) []domain.SpecEdit {
	var out []domain.SpecEdit
	for _, k := range keys {
		out = append(out, domain.SpecEdit{Key: k, Value: "x"})
	}
	return out
}

// The two ways a thread changes a repository's settings are two rows of one rule: the link may write the slack key, a
// held repository's edits the setup key, and nothing else is on either row, however the key is written.
func TestEachReachOfAThreadMayWriteItsOneKeyAndNoOther(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		reach domain.ThreadReach
		keys  []string
		off   string
	}{
		{"link, its line", domain.ReachLink, []string{"slack"}, ""},
		{"link, setup", domain.ReachLink, []string{"setup"}, "setup"},
		{"held, its line", domain.ReachHeld, []string{"setup"}, ""},
		{"held, setup twice", domain.ReachHeld, []string{"setup", "setup"}, ""},
		{"held, slack", domain.ReachHeld, []string{"slack"}, "slack"},
		{"held, hosts beside setup", domain.ReachHeld, []string{"setup", "hosts"}, "hosts"},
		{"held, secrets", domain.ReachHeld, []string{"secrets.deploy"}, "secrets.deploy"},
		{"held, read", domain.ReachHeld, []string{"read"}, "read"},
		{"held, prompts", domain.ReachHeld, []string{"prompts.permissions"}, "prompts.permissions"},
		{"held, another case", domain.ReachHeld, []string{"Setup"}, "Setup"},
		{"held, below setup", domain.ReachHeld, []string{"setup.hosts"}, "setup.hosts"},
		{"held, out of setup", domain.ReachHeld, []string{"setup..hosts"}, "setup..hosts"},
		{"held, padded", domain.ReachHeld, []string{" setup"}, " setup"},
	}
	for _, c := range cases {
		got := c.reach.KeysRefusal(threadWeb, edits(c.keys...))
		if (got != "") != (c.off != "") {
			t.Errorf("%s: refusal %q, want refused for %q", c.name, got, c.off)
			continue
		}
		if c.off != "" && (!strings.Contains(got, "\""+c.off+"\"") || !strings.Contains(got, "Settings page") || !strings.Contains(got, threadWeb.String())) {
			t.Errorf("%s: refusal %q, want it to name %q, the repository and the Settings page", c.name, got, c.off)
		}
	}
}

// A thread holds a repository when its access list names it with some action: never the home it stands in, one it
// merely names, or one it holds nothing on; and a task with a repository of its own holds none beside it.
func TestAThreadHoldsOnlyTheRepositoriesItsAccessNames(t *testing.T) {
	t.Parallel()
	read := []domain.ForgeAction{domain.ForgeRead}
	thread := domain.Task{OwnsNoRepo: true, Repo: threadHome, Repos: []domain.TaskRepo{{Repo: threadHome, Actions: read}, {Repo: threadWeb, Actions: read}, {Repo: threadAPI}}}
	for repo, want := range map[domain.Repo]bool{threadWeb: true, threadAPI: false, threadHome: false, {Host: "github.com", Path: "oursky/other"}: false} {
		if got := thread.Holds(repo); got != want {
			t.Errorf("thread holds %s: %v, want %v", repo, got, want)
		}
	}
	own := domain.Task{Repo: threadHome, Repos: thread.Repos}
	if own.Holds(threadWeb) {
		t.Error("a task with a repository of its own holds another through this rule")
	}
}
