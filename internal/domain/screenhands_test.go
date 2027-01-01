package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// The two lines moor types at a change of hands on the screen open with moor's own words, then read word for word as
// the design wrote them, and read as moor's, while a person's line that quotes one mid-text stays the person's.
func TestTheScreenLinesReadAsWrittenAndAsMoorsOwn(t *testing.T) {
	t.Parallel()
	for kind, want := range map[domain.EventKind]string{
		domain.KindScreenTaken:    "moor: screen: Ana Lee took over the screen of Box main. Leave the desktop, the browser and the phone alone until moor says Ana Lee handed it back; work on files meanwhile.",
		domain.KindScreenReturned: "moor: screen: Ana Lee handed back the screen of Box main. The page or the phone may have changed: look again before you act.",
	} {
		got := domain.ScreenLine(kind, "Ana Lee", domain.MainBox)
		if got != want {
			t.Errorf("%s types\n %q\nwant\n %q", kind, got, want)
		}
		if !(domain.MessageData{Role: domain.RolePerson, Source: domain.SourceTranscript, Text: got + "\n"}).ByMoor() {
			t.Errorf("%s: the log's copy of %q reads as a person's", kind, got)
		}
		if (domain.MessageData{Role: domain.RolePerson, Source: domain.SourceTranscript, Text: "why did it say " + got}).ByMoor() {
			t.Errorf("%s: a person quoting the line reads as moor's", kind)
		}
	}
}
