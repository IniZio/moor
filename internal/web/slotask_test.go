package web

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskWhoseBoxWaitsForASlotSaysWhoHoldsThem(t *testing.T) {
	w := domain.Wait{Kind: domain.WaitBoxSlot, Holders: []domain.TaskID{"12", "14"}, Boxes: []domain.BoxHolder{{Key: "b1", Name: "api", Owner: "kai"}}}
	v := slotAskView(w, "engine-03", 1).naming(w, personNames{"kai": "kai"})
	for _, want := range []string{"waits for a free slot", "starts by itself", "Other tasks asked before it", "engine-03's slots are taken by #12, #14 and "} {
		if !strings.Contains(v.Line(), want) {
			t.Errorf("the line %q does not say %q", v.Line(), want)
		}
	}
	if got := waitTag(v); got != "its Box waits for a free slot" {
		t.Errorf("its tag is %q", got)
	}
}

func TestTheHostsPageSaysWhatItsNumberCounts(t *testing.T) {
	m := domain.Machine{ID: "r1", Name: "engine-03", Slots: 3}
	if got := slotsViewOf(m, domain.MachineLinked, m.HeardAt).Counts(); !strings.HasPrefix(got, "Counts tasks") {
		t.Errorf("a host that does not say counts by %q", got)
	}
	m.Can = &domain.HostFacts{RoomByBox: true}
	if got := slotsViewOf(m, domain.MachineLinked, m.HeardAt).Counts(); !strings.HasPrefix(got, "Counts Boxes") {
		t.Errorf("a host that counts Boxes says %q", got)
	}
}
