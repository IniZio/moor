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

func TestABoxTheClusterHasNoRoomToWakeGoesBackToSleepWithTheReason(t *testing.T) {
	for _, c := range []struct {
		busy *wire.Error
		want domain.HeldBoxState
	}{
		{wire.NoRoom("3 Insufficient memory."), domain.HeldBoxAsleep},
		{&wire.Error{Code: wire.CodeBusy, Msg: "this host is restarting for an update"}, domain.HeldBoxRunning},
	} {
		k, b := heldSleepRig(t, time.Hour)
		k.startedElsewhere()
		k.link.mu.Lock()
		k.link.boxErr = c.busy
		k.link.mu.Unlock()
		k.pass()
		row, err := k.boxRow(b.Key)
		if err != nil || row.State != c.want || c.want == domain.HeldBoxAsleep && row.Reason != c.busy.Msg {
			t.Errorf("after %q the row is %s with %q, %v, want %s", c.busy.Msg, row.State, row.Reason, err, c.want)
		}
	}
}
