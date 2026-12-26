package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The line that reopened a task says what its agent reads before it, and what was said of a line held for a start is not
// added to it.
func TestTheLineThatReopenedATaskSaysTheAgentReadsTheConversationSoFarFirst(t *testing.T) {
	s := new(script)
	s.note(sec(1), domain.PhaseReopened, "Mia")
	s.add(sec(2), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "also add a test", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart})
	th := threadWith(domain.Task{State: domain.Queued, Harness: "claude"}, nil, s.rows, nil, "")
	if len(th.Items) != 1 {
		t.Fatalf("items = %+v, want the one line", th.Items)
	}
	want := "Reopened by Mia. claude reads the conversation so far, then this line."
	if got := th.Items[0].Note; got != want {
		t.Errorf("the note is %q, want %q", got, want)
	}
	if strings.Contains(th.Items[0].Note, "prompt") {
		t.Errorf("the note %q still names the prompt", th.Items[0].Note)
	}
}
