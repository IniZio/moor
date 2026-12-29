package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// TestThreadTaskReadAndHandoverTellMoorsOwnLinesAsMoors reads the log's copy of a line moor typed itself, as nightly
// logged one on 28 Dec, through the three readers: task_read prints moor as its speaker, the page shows no line, and the
// handover summary tells nothing.
func TestThreadTaskReadAndHandoverTellMoorsOwnLinesAsMoors(t *testing.T) {
	t.Parallel()
	exec := domain.Command{Run: 1, Box: domain.MainBox, N: 1, Phase: domain.CommandEnded}.Line()
	starts, _ := domain.StartsEndedLine(nil, nil)
	for _, text := range []string{exec, starts, domain.SlotBackLine, domain.SlotBackStoppedLine} {
		s := new(script)
		personRow(s, sec(1), domain.SourceTranscript, "", text)
		if got := rowText(s.rows[0]); !strings.Contains(got, "\tmessage\tmoor\n") {
			t.Errorf("task_read prints moor's line as %q", got)
		}
		if th := threadOf(nil, s.rows, nil, ""); len(th.Items) != 0 {
			t.Errorf("page lines = %q, want none", authors(th))
		}
		if got := domain.Handover("fix the build", s.rows); strings.Contains(got, "terminal wrote") {
			t.Errorf("the summary tells moor's line as a person's:\n%s", got)
		}
	}
}

// TestThreadKeepsAPersonsLineThatQuotesMoorsWordsMidText reads a person's line typed in the terminal that only quotes
// moor's words after its start: it stays the person's in all three readers.
func TestThreadKeepsAPersonsLineThatQuotesMoorsWordsMidText(t *testing.T) {
	t.Parallel()
	text := "why did it say " + domain.Command{Run: 1, Box: domain.MainBox, N: 1, Phase: domain.CommandEnded}.Line()
	s := new(script)
	personRow(s, sec(1), domain.SourceTranscript, "", text)
	if got := rowText(s.rows[0]); !strings.Contains(got, "\tmessage\tperson\n") {
		t.Errorf("task_read prints a person's line as %q", got)
	}
	if got, want := authors(threadOf(nil, s.rows, nil, "")), inTheTerminal+":"+text; got != want {
		t.Errorf("page lines = %q, want %q", got, want)
	}
	if got := domain.Handover("fix the build", s.rows); !strings.Contains(got, "someone in the terminal wrote") {
		t.Errorf("the summary leaves out a person's line:\n%s", got)
	}
}
