package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARefusedStartNoteCarriesTheAskedNameApartFromTheReason(t *testing.T) {
	for name, c := range map[string]struct{ asked, reason string }{
		"a plain name":          {"Project map", "the saved task \"Regression check\" does not list \"Project map\"."},
		"a name with a colon":   {"Map: v2", "no saved task is named \"Map: v2\" any more"},
		"a name with a quote":   {"the \"big\" map", "this run has started 3 tasks already, the most a run starts"},
		"a reason with a colon": {"Project map", "it lists: \"Prepare\", \"Project map\""},
	} {
		text := domain.NoteText(domain.PhaseTaskRefused, domain.RefusedStartDetail(c.asked, c.reason))
		phase, detail := domain.NotePhase(text)
		if phase != domain.PhaseTaskRefused {
			t.Fatalf("%s: phase %q", name, phase)
		}
		if gotName, gotReason := domain.ReadRefusedStart(detail); gotName != c.asked || gotReason != c.reason {
			t.Errorf("%s: read name %q reason %q, want %q and %q", name, gotName, gotReason, c.asked, c.reason)
		}
	}
}

func TestARefusedStartNoteWrittenBeforeTheNameWasKeptReadsAsAReasonWithNoName(t *testing.T) {
	for _, old := range []string{
		"this run has started 3 tasks already, the most a run starts",
		"the saved task \"Regression check\" does not list \"Project map\"",
		"no saved task \"Regression check\" is left to say which tasks this task may start",
	} {
		if name, reason := domain.ReadRefusedStart(old); name != "" || reason != old {
			t.Errorf("%q read as name %q reason %q, want no name and the text as the reason", old, name, reason)
		}
	}
}

func TestARefusedStartNoteOfAnEmptyNameReadsAsNoName(t *testing.T) {
	detail := domain.RefusedStartDetail("", "no saved task is named \"\" any more")
	if name, reason := domain.ReadRefusedStart(detail); name != "" || reason != "no saved task is named \"\" any more" {
		t.Errorf("read name %q reason %q", name, reason)
	}
}
