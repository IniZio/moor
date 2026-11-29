package settings_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/settings"
)

func TestTheExampleFetchesAnyAllowedRepository(t *testing.T) {
	for _, line := range []string{`"GET /{allowed}.git/info/refs"`, `"POST /{allowed}.git/git-upload-pack"`} {
		if !strings.Contains(settings.InitialText, line) {
			t.Errorf("the example's git rule lacks %s", line)
		}
	}
}

// A task's token carries contents and pull requests only, so GitHub refuses an issue mutation the example allows.
func TestTheExampleAllowsNoIssueMutation(t *testing.T) {
	for _, m := range []string{"createIssue", "updateIssue"} {
		if strings.Contains(settings.InitialText, m+"\n") {
			t.Errorf("the example settings allow %s", m)
		}
	}
	for _, m := range []string{"createPullRequest", "addComment", "updateIssueComment"} {
		if !strings.Contains(settings.InitialText, m) {
			t.Errorf("the example settings lost %s", m)
		}
	}
}
