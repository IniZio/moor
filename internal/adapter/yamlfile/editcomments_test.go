package yamlfile_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// commentedSettings are a repository's settings with a comment on every key, as a person writes them.
const commentedSettings = `# The settings of shop-web.
setup: make setup # the default
hosts:
  - a.example.com # Mia's host
read:
  - github.com/o/lib # the library
env:
  A: "1" # the first
`

// An edit's value written with a comment anywhere in it, head, line or foot, or inside a list or a mapping, writes
// its key with no comment, and so does an edit of a key whose stored lines held one: the lines of a changed key are its
// value alone. Every comment on a key the edits do not touch stays as typed.
func TestAnEditWritesItsKeyWithNoComment(t *testing.T) {
	t.Parallel()
	kept := []string{"# The settings of shop-web.\n", "setup: make setup # the default\n", "  - a.example.com # Mia's host\n", "  - github.com/o/lib # the library\n", "  A: \"1\" # the first\n"}
	for name, c := range map[string]struct {
		edit domain.SpecEdit
		was  string
	}{
		"a line comment":             {set("read", "[github.com/o/ui] # Mia approved"), "read:\n  - github.com/o/lib # the library\n"},
		"a head comment":             {set("read", "# Mia approved\n[github.com/o/ui]"), "read:\n  - github.com/o/lib # the library\n"},
		"a foot comment":             {set("read", "[github.com/o/ui]\n\n# Mia approved\n"), "read:\n  - github.com/o/lib # the library\n"},
		"a comment inside a list":    {set("read", "- github.com/o/ui # Mia approved\n# Kai too\n- github.com/o/x"), "read:\n  - github.com/o/lib # the library\n"},
		"a comment inside a map":     {set("env", "A: \"1\" # Mia approved\n# Kai too\nB: \"2\""), "env:\n  A: \"1\" # the first\n"},
		"a comment on a flow map":    {set("env", "{A: \"2\"} # Mia approved"), "env:\n  A: \"1\" # the first\n"},
		"a stored comment on a key":  {set("setup", "make ci"), "setup: make setup # the default\n"},
		"a stored comment in a list": {set("hosts", "[a.example.com, b.example.com]"), "hosts:\n  - a.example.com # Mia's host\n"},
	} {
		got, err := yamlfile.ApplyEdits([]byte(commentedSettings), []domain.SpecEdit{c.edit})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		wantNoCommentButUntouched(t, name, string(got), strings.Replace(commentedSettings, c.was, "", 1), kept)
	}
}

// wantNoCommentButUntouched checks that got, the text an edit wrote, keeps each kept line rest still holds, rest being the
// settings without the edited key, and holds no other comment.
func wantNoCommentButUntouched(t *testing.T, name, got, rest string, kept []string) {
	t.Helper()
	changed := got
	for _, k := range kept {
		if !strings.Contains(rest, k) {
			continue
		}
		if !strings.Contains(got, k) {
			t.Errorf("%s: the untouched line %q is gone:\n%s", name, k, got)
		}
		changed = strings.Replace(changed, k, "", 1)
	}
	if strings.Contains(changed, "#") {
		t.Errorf("%s: the edited key carries a comment:\n%s", name, got)
	}
}
