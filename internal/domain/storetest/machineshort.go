package storetest

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func hostShort(t *testing.T, s MachineStore) {
	joined(t, s, "m1", "host-a")
	if m := machine(t, s, "m1"); m.Short != (domain.HostShort{}) {
		t.Fatalf("a new machine is short of %+v", m.Short)
	}
	for _, short := range []domain.HostShort{{Phase: domain.PhaseLowCPU, Detail: "host-a has under 2 processors free"}, {}} {
		must(t, s.NoteShort(context.Background(), "m1", short))
		if m := machine(t, s, "m1"); m.Short != short {
			t.Errorf("the row says %+v, want %+v", m.Short, short)
		}
	}
}
