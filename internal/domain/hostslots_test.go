package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAHostRunsTheNumberAPersonSetAndElseWhatItsRunnerReports(t *testing.T) {
	t.Parallel()
	one, two, ninetyNine := 1, 2, 99
	for _, c := range []struct {
		name     string
		set      *int
		reported int
		want     int
	}{
		{"nothing set, the runner reports one", nil, 1, 1},
		{"nothing set, the runner reports four", nil, 4, 4},
		{"nothing set and no link has reported", nil, 0, 0},
		{"set below what the runner reports", &one, 4, 1},
		{"set above what the runner reports", &ninetyNine, 1, 99},
		{"set to what the runner reports", &two, 2, 2},
		{"set before any link reported", &two, 0, 2},
	} {
		if got := domain.EffectiveSlots(c.set, c.reported); got != c.want {
			t.Errorf("%s: %d slots, want %d", c.name, got, c.want)
		}
		if got := (domain.Machine{Slots: c.reported, SlotsSet: c.set}).SlotCount(); got != c.want {
			t.Errorf("%s: the host row says %d slots, want %d", c.name, got, c.want)
		}
	}
}

func TestOnlyAWholeNumberFromOneToNinetyNineIsAHostsSlots(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]bool{-1: false, 0: false, 1: true, 2: true, 99: true, 100: false} {
		if got := domain.ValidSlots(n); got != want {
			t.Errorf("ValidSlots(%d) = %v, want %v", n, got, want)
		}
	}
}
