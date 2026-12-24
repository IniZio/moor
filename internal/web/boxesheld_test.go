package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheSavedTaskPageShowsTheBoxesASavedTaskThatSaysBoxesHolds(t *testing.T) {
	t.Parallel()
	spec := reviewSpec(t)
	spec.Boxes = 2
	h, _, _ := formReplica(t, spec)
	body := call(h, http.MethodGet, "/task-specs/review?view=yaml", nil).Body.String()
	hasAll(t, body, `data-key="boxes"`, "Holds at once", "2 Boxes")
	one, _, _ := formReplica(t, reviewSpec(t))
	if body := call(one, http.MethodGet, "/task-specs/review?view=yaml", nil).Body.String(); strings.Contains(body, `data-key="boxes"`) {
		t.Errorf("a row for a saved task that does not say boxes")
	}
}

// slotsFull is one linked machine whose slot is taken, as the Tasks list reads the machines.
type slotsFull struct{ noMachines }

func (slotsFull) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{{ID: "m1", PubKey: []byte{1}, Holder: "r1", HeardAt: time.Now(), Running: 1}}, nil
}

func (slotsFull) WaitingFor(context.Context, domain.Task) (domain.Wait, error) {
	return domain.Wait{Kind: domain.WaitSlotsTaken, Holders: []domain.TaskID{"12"}}, nil
}

func queuedHolding(boxes int) domain.Task {
	t := mapRun("20", domain.Queued)
	t.Boxes = boxes
	return t
}

func TestAQueuedTaskThatHoldsTwoBoxesSaysItWaitsForTwoFreeSlots(t *testing.T) {
	s := &server{deps: Deps{Tasks: parentTask{oneTask{t: queuedHolding(2)}}, Machines: slotsFull{}}}
	v := s.waitsFor(context.Background(), queuedHolding(2))
	if v == nil || v.Line() != "Queued for 2 free slots. Every machine's slots are taken by #12." || waitTag(v) != "queued for 2 free slots" {
		t.Fatalf("wait = %+v, want the long and the short reason to say 2 free slots", v)
	}
	rows := make([]rowView, 1)
	s.markWaits(context.Background(), []domain.TaskListing{{Task: queuedHolding(2)}}, rows)
	if rows[0].Wait != "queued for 2 free slots" {
		t.Errorf("row tail %q, want queued for 2 free slots", rows[0].Wait)
	}
}

func TestAQueuedTaskThatHoldsOneBoxReadsAsItAlwaysDid(t *testing.T) {
	s := &server{deps: Deps{Tasks: parentTask{oneTask{t: queuedHolding(0)}}, Machines: slotsFull{}}}
	for _, boxes := range []int{0, 1} {
		v := s.waitsFor(context.Background(), queuedHolding(boxes))
		if v == nil || v.Line() != "Queued for a free slot. Every machine's slots are taken by #12." || waitTag(v) != "queued for a free slot" {
			t.Errorf("boxes %d: wait = %+v, want a free slot", boxes, v)
		}
		rows := make([]rowView, 1)
		s.markWaits(context.Background(), []domain.TaskListing{{Task: queuedHolding(boxes)}}, rows)
		if rows[0].Wait != "queued for a free slot" {
			t.Errorf("boxes %d: row tail %q", boxes, rows[0].Wait)
		}
	}
}
