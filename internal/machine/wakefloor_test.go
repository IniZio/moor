package machine

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWakeWaitsWithOneNoteWhileTheMachineIsShortOfMemory(t *testing.T) {
	k, ended := startsRig(t)
	*ended = true
	k.link.mem = 2 << 30
	k.placeOnce()
	k.placeOnce()
	if got := k.load("t1"); !got.WaitsForStarted() || len(k.link.sends) != 0 {
		t.Fatalf("t1 is %s with %d lines typed on a machine short of memory, want still waiting", got.State, len(k.link.sends))
	}
	if n := k.notes("t1", domain.PhaseLowMemory); n != 1 {
		t.Fatalf("t1 has %d low-memory notes after two ticks, want one", n)
	}
	k.link.mem = 8 << 30
	k.placeOnce()
	if got := k.load("t1"); got.State != domain.Running || len(k.link.sends) != 1 {
		t.Fatalf("with 8 GiB available t1 is %s with %d lines typed, want running with the line", got.State, len(k.link.sends))
	}
}
