package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The line that reopened a task says what its agent picks up: its saved session, by the time it was saved, once the
// start carries it, and the written summary otherwise, or when the session could not be put back.
func TestTheLineThatReopenedATaskSaysWhetherTheAgentPicksUpItsSavedSessionOrASummary(t *testing.T) {
	summary := "Reopened by Mia. claude gets a written summary of this conversation."
	cases := []struct {
		name  string
		notes [][2]string
		want  string
	}{
		{"no session", nil, summary},
		{"its saved session", [][2]string{{domain.PhaseSessionResume, "2026-12-26T10:42:00Z"}}, "Reopened by Mia. claude picks up its saved session from 26 Dec 10:42."},
		{"a session not put back", [][2]string{{domain.PhaseSessionResume, "2026-12-26T10:42:00Z"}, {domain.PhaseSessionNotResumed, domain.UnresumedWords("claude", "its saved files could not be fetched")}}, summary},
		{"an older runner", [][2]string{{domain.PhaseSessionNotResumed, domain.UnresumedWords("claude", "its machine's runner is too old to put it back")}}, summary},
	}
	for _, c := range cases {
		s := new(script)
		s.note(sec(1), domain.PhaseReopened, "Mia")
		s.add(sec(2), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "also add a test", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart})
		for i, n := range c.notes {
			s.note(sec(3+i), n[0], n[1])
		}
		th := threadWith(domain.Task{State: domain.Queued, Harness: "claude"}, nil, s.rows, nil, "")
		if len(th.Items) != 1 {
			t.Fatalf("%s: items = %+v, want the one line", c.name, th.Items)
		}
		if got := th.Items[0].Note; got != c.want {
			t.Errorf("%s: the note is %q, want %q", c.name, got, c.want)
		}
	}
}
