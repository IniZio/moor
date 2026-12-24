package web

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// rowMachines is machines read from their rows, as the machine service reads them, with holders on the busy ones.
type rowMachines struct {
	noMachines
	ms      []domain.Machine
	holders []domain.TaskID
}

func (s rowMachines) Machines(context.Context) ([]domain.Machine, error) { return s.ms, nil }

func (s rowMachines) WaitingFor(context.Context, domain.Task) (domain.Wait, error) {
	w := domain.WaitOf(s.ms, time.Now())
	if len(w.Busy) > 0 {
		w.Holders = s.holders
	}
	return w, nil
}

func busyMachine(short domain.HostShort) rowMachines {
	m := domain.Machine{ID: "m1", Name: "engine-03", PubKey: []byte{1}, Holder: "r1", HeardAt: time.Now(), Running: 1, Short: short}
	return rowMachines{ms: []domain.Machine{m}, holders: []domain.TaskID{"1932"}}
}

// shortWaitOf is the card, the JSON and the row tail of a queued task that holds boxes slots on machines ms.
func shortWaitOf(t *testing.T, ms rowMachines, boxes int) (*waitView, *jsonWaiting, string) {
	t.Helper()
	s := &server{deps: Deps{Tasks: parentTask{oneTask{t: queuedHolding(boxes)}}, Machines: ms}}
	v := s.waitsFor(context.Background(), queuedHolding(boxes))
	rows := make([]rowView, 1)
	s.markWaits(context.Background(), []domain.TaskListing{{Task: queuedHolding(boxes)}}, rows)
	return v, jsonWaitingOf(v), rows[0].Wait
}

func TestAQueuedTaskSaysItWaitsForTheResourceItsMachinesHostIsShortOf(t *testing.T) {
	for _, short := range []domain.HostShort{
		{Phase: domain.PhaseLowCPU, Detail: "engine-03 has under 2 processors free"},
		{Phase: domain.PhaseLowMemory, Detail: "engine-03 has under 4 GiB available"},
	} {
		wantShortWait(t, short)
	}
}

// wantShortWait checks the card, the JSON and the row tail of a task its machine holds back for short.
func wantShortWait(t *testing.T, short domain.HostShort) {
	t.Helper()
	waits := "Q" + strings.TrimPrefix(short.Phase, "q") + "."
	v, j, tail := shortWaitOf(t, busyMachine(short), 0)
	if v == nil || v.Waits != waits || v.Head != short.Detail+"." || waitTag(v) != short.Phase {
		t.Fatalf("%s: wait = %+v, want %q over %q", short.Phase, v, waits, short.Detail+".")
	}
	want := &jsonWaiting{Reason: string(domain.WaitHostShort), Text: waits + " " + short.Detail + ".", Tasks: []string{}}
	if !reflect.DeepEqual(j, want) {
		t.Errorf("%s: JSON %+v, want %+v", short.Phase, j, want)
	}
	if tail != short.Phase {
		t.Errorf("%s: row tail %q", short.Phase, tail)
	}
	var html strings.Builder
	if err := runBody(runView{WaitsFor: v}, "result").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), short.Detail+".") {
		t.Errorf("%s: the card lacks %q", short.Phase, short.Detail+".")
	}
}

func TestAShortageThatEndedLeavesTheSlotsWait(t *testing.T) {
	for boxes, want := range map[int]string{0: "Queued for a free slot. Every machine's slots are taken by #1932.", 2: "Queued for 2 free slots. Every machine's slots are taken by #1932."} {
		v, j, tail := shortWaitOf(t, busyMachine(domain.HostShort{}), boxes)
		if v == nil || v.Line() != want || j.Reason != string(domain.WaitSlotsTaken) || tail != waitTag(v) {
			t.Errorf("boxes %d: wait = %+v, tail %q, want %q", boxes, v, tail, want)
		}
	}
}

func TestATaskHoldingTwoSlotsThatAShortageHoldsSaysTheShortage(t *testing.T) {
	short := domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "engine-03 has under 2 processors free"}
	v, j, tail := shortWaitOf(t, busyMachine(short), 2)
	if v == nil || v.Line() != "Queued for processors. engine-03 has under 2 processors free." || j.Reason != string(domain.WaitHostShort) {
		t.Fatalf("wait = %+v, want the processor wait", v)
	}
	if tail != "queued for processors" || waitTag(v) != "queued for processors" {
		t.Errorf("row tail %q, tag %q, want queued for processors", tail, waitTag(v))
	}
}

// The row tail and the tag beside the run title say a reconnecting machine as the other waits for a machine do.
func TestAReconnectingWaitIsTaggedQueuedForAMachine(t *testing.T) {
	v := waitViewOf(domain.Wait{Kind: domain.WaitReconnecting, Machines: []domain.RunnerID{"m1"}}, domain.Machine{ID: "m1", Name: "engine-03"})
	if got := waitTag(v); got != "queued for a machine" {
		t.Errorf("tag %q, want queued for a machine", got)
	}
}
