package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// logCopy adds the agent log's copy of a line, marked as the runner marked it, or unmarked as a runner before the mark
// tells it.
func logCopy(s *script, text string, typed *domain.Typed) {
	s.add(sec(1), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript, ID: "u1", Typed: typed})
}

func TestALineMoorTypedIsNoPageLineAndTaskReadPrintsItAsMoors(t *testing.T) {
	c := domain.Command{Run: 1, Box: domain.MainBox, N: 1, Phase: domain.CommandEnded}
	s := new(script)
	logCopy(s, c.Line(), &domain.Typed{ID: c.LineID(), By: domain.TypistMoor})
	if th := threadOf(nil, s.rows, nil, ""); len(th.Items) != 0 {
		t.Errorf("page lines = %q, want none", authors(th))
	}
	if got := rowText(s.rows[0]); !strings.Contains(got, "\tmessage\tmoor\n") {
		t.Errorf("task_read prints moor's line as %q", got)
	}
}

func TestALineALogTellsWithNoMarkIsAPersonsInTheTerminal(t *testing.T) {
	for _, text := range []string{domain.SlotBackLine, "please also run the linter"} {
		s := new(script)
		logCopy(s, text, nil)
		th := threadOf(nil, s.rows, nil, "")
		if got, want := authors(th), inTheTerminal+":"+text; got != want {
			t.Errorf("page lines = %q, want %q", got, want)
		}
		if got := rowText(s.rows[0]); !strings.Contains(got, "\tmessage\tperson\n") {
			t.Errorf("task_read prints an unmarked line as %q", got)
		}
	}
}
