package slacktest

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// docScope is the first cell of a row of a scope table: the scope in backticks.
var docScope = regexp.MustCompile("^\\| `([a-z_.:]+)` \\|")

// The scopes doc/slack-app.md tells a person to add are the scopes the fake's app is installed with, so the doc and the
// fake cannot drift apart.
func TestTheFakesDefaultScopesAreTheBotScopesTheDocListsToAdd(t *testing.T) {
	t.Parallel()
	doc, err := os.ReadFile("../../../../doc/slack-app.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(doc), "## Bot scopes")
	if !found {
		t.Fatal("doc/slack-app.md has no Bot scopes section")
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	var listed []string
	for line := range strings.SplitSeq(section, "\n") {
		if m := docScope.FindStringSubmatch(line); m != nil {
			listed = append(listed, m[1])
		}
	}
	got, want := slices.Sorted(slices.Values(DefaultScopes)), slices.Sorted(slices.Values(listed))
	if !slices.Equal(got, want) {
		t.Errorf("the fake's DefaultScopes are %v, the doc's bot scopes are %v, want them equal", got, want)
	}
}
