package domain_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskTakesNoSlotAtItsStartOnAHostWhoseNumberCountsBoxes(t *testing.T) {
	full := domain.Room{Slots: 1, Taken: 1, ByBox: true}
	queue := []domain.PlaceTask{{ID: "t1", Slots: 1}, {ID: "t2", Slots: 1}}
	if p := domain.Place("r1", full, queue); !full.Takes() || !slices.Equal(p.Starts, []domain.TaskID{"t1", "t2"}) {
		t.Errorf("with every slot taken by Boxes the host takes %v and starts %v, want both tasks", full.Takes(), p.Starts)
	}
	if full.TakesBox() {
		t.Error("the full host takes another Box")
	}
	byTask := full
	byTask.ByBox = false
	if p := domain.Place("r1", byTask, queue); byTask.Takes() || len(p.Starts) != 0 {
		t.Errorf("a full host that counts tasks starts %v, want none", p.Starts)
	}
	draining := full
	draining.Draining = true
	if p := domain.Place("r1", draining, queue); draining.Takes() || len(p.Starts) != 0 {
		t.Errorf("a draining host starts %v, want none", p.Starts)
	}
}

func TestAFreeSlotAnAskWaitsForTakesNoOtherBox(t *testing.T) {
	r := domain.Room{Slots: 2, Free: 1, Taken: 1, ByBox: true}
	if !r.TakesBox() {
		t.Error("a host with a free slot takes no Box")
	}
	r.Asks = []domain.QueuedTask{{ID: "t1", Slots: 2}}
	if r.TakesBox() {
		t.Error("a Box passes the task that waits for a slot")
	}
}

func TestAQueuedBoxKeepsWhenItBeganToWaitAndWhatItWasBefore(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	row := func(after time.Duration, s domain.BoxState) domain.EventRow {
		b, err := json.Marshal(domain.BoxData{State: s})
		if err != nil {
			t.Fatal(err)
		}
		return domain.EventRow{Kind: domain.KindBox, Data: b, At: at.Add(after)}
	}
	for _, c := range []struct {
		name   string
		rows   []domain.EventRow
		since  time.Duration
		before domain.BoxState
	}{
		{"never made", []domain.EventRow{row(0, domain.BoxQueued), row(time.Minute, domain.BoxQueued)}, 0, ""},
		{"made before", []domain.EventRow{row(0, domain.BoxReady), row(time.Minute, domain.BoxStopped), row(2*time.Minute, domain.BoxQueued), row(3*time.Minute, domain.BoxQueued)}, 2 * time.Minute, domain.BoxStopped},
	} {
		got := domain.BoxStatesOf(c.rows)
		if len(got) != 1 || got[0].State != domain.BoxQueued || !got[0].Since.Equal(at.Add(c.since)) || got[0].Before() != c.before {
			t.Errorf("%s: %+v, before %q, want queued since %v and %q before", c.name, got, got[0].Before(), at.Add(c.since), c.before)
		}
	}
}
