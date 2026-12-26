package domain_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The slack key names the channel a prompt starts a task from, as well as the channel a saved task tells, and the words
// the agent reads say both.
func TestTheSlackKeyNamesWhereAPromptStartsATaskAsWellAsWhereSavedTasksNotify(t *testing.T) {
	var form string
	for _, k := range domain.RepoSpecKeys() {
		if k.Name == string(domain.NotifySlack) {
			form = k.Form
		}
	}
	for _, want := range []string{"starts a task on this repository", "saved tasks that notify slack"} {
		if !strings.Contains(form, want) {
			t.Errorf("the slack key reads %q, want %q in it", form, want)
		}
	}
}
