package machine

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// A Kubernetes host deletes the pod of a Box it puts to sleep, so it lists the Box's launch with no main Box. A Start on
// the replica without the link leaves the wake to the next pass.
func TestAPassStartsABoxWokenElsewhereWhoseHostListsNoContainerOfIt(t *testing.T) {
	for what, parts := range map[string][]wire.ListedPart{
		"no main Box": {{Name: "desk", State: wire.PartMissing}},
		"it missing":  {{Name: "box", State: wire.PartMissing}},
	} {
		k, b := heldSleepRig(t, time.Hour)
		k.link.parts[string(b.Key)] = parts
		k.pass()
		if n := k.link.count(wire.KindBoxStart); n != 1 || k.heldState(b.Key) != domain.HeldBoxRunning {
			t.Errorf("%s listed: %d box.start with the row %s, want one start", what, n, k.heldState(b.Key))
		}
	}
}
