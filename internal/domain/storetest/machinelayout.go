package storetest

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func machineLayout(t *testing.T, s MachineStore) {
	joined(t, s, "m1", "host-a")
	if m := machine(t, s, "m1"); m.Layout != domain.MachineLayoutUnknown {
		t.Fatalf("a machine that never linked lays trees out in %q, want unknown", m.Layout)
	}
	ctx := context.Background()
	for _, c := range []struct {
		layout  domain.MachineLayout
		changed bool
	}{{domain.MachineLayoutRoot, true}, {domain.MachineLayoutRoot, false}, {domain.MachineLayoutPerRepo, true}} {
		changed, err := s.NoteLayout(ctx, "m1", c.layout)
		if err != nil || changed != c.changed {
			t.Errorf("note %q: changed %v, %v, want %v", c.layout, changed, err, c.changed)
		}
		if m := machine(t, s, "m1"); m.Layout != c.layout {
			t.Errorf("the row says %q, want %q", m.Layout, c.layout)
		}
	}
}
