package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestQueuedWaitOfSaysWhatHoldsAQueuedTaskThatHoldsSlots(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Second)
	// full is a linked machine of slots slots, running tasks that hold held of them.
	full := func(id string, slots, held int) domain.Machine {
		running := 0
		if held > 0 {
			running = 1
		}
		return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), Holder: "r1", HeardAt: fresh, Slots: slots, Held: held, Running: running}
	}
	two, one := domain.QueuedTask{ID: "2039", Slots: 2}, domain.QueuedTask{ID: "2040", Slots: 1}
	behind := func(q domain.QueuedTask) domain.Wait { return domain.Wait{Kind: domain.WaitBehindQueued, First: q} }
	taken := func(ids ...string) domain.Wait {
		w := domain.Wait{Kind: domain.WaitSlotsTaken}
		for _, id := range ids {
			w.Busy = append(w.Busy, domain.RunnerID(id))
		}
		return w
	}
	short := full("s1", 3, 1)
	short.Short = domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "s1 has under 2 processors free"}
	draining := full("d1", 3, 0)
	draining.DrainingSince = now.Add(-time.Hour)
	offline := domain.Machine{ID: "o1", PubKey: []byte("k"), HeardAt: now.Add(-time.Hour)}
	for name, c := range map[string]struct {
		ms    []domain.Machine
		ahead []domain.QueuedTask
		slots int
		want  domain.Wait
	}{
		"3 slots, 2 held, a task of 2 ahead, task of 1":                        {[]domain.Machine{full("m1", 3, 2)}, []domain.QueuedTask{two}, 1, behind(two)},
		"the same with 3 held":                                                 {[]domain.Machine{full("m1", 3, 3)}, []domain.QueuedTask{two}, 1, taken("m1")},
		"2 held, nobody ahead":                                                 {[]domain.Machine{full("m1", 3, 2)}, nil, 1, domain.Wait{}},
		"1 held, ahead one of 1, task of 1":                                    {[]domain.Machine{full("m1", 3, 1)}, []domain.QueuedTask{one}, 1, domain.Wait{}},
		"2 held, ahead one of 1, task of 1":                                    {[]domain.Machine{full("m1", 3, 2)}, []domain.QueuedTask{one}, 1, taken("m1")},
		"what is left does not cover the task's own slots":                     {[]domain.Machine{full("m1", 3, 2)}, []domain.QueuedTask{two}, 2, taken("m1")},
		"the task of 2 fits beside a task of 1 ahead":                          {[]domain.Machine{full("m1", 4, 1)}, []domain.QueuedTask{one}, 2, domain.Wait{}},
		"a task that fits ahead takes its slots":                               {[]domain.Machine{full("m1", 4, 1)}, []domain.QueuedTask{one, one}, 2, taken("m1")},
		"a task ahead after the one that blocks takes none":                    {[]domain.Machine{full("m1", 3, 2)}, []domain.QueuedTask{two, one}, 1, behind(two)},
		"the first that does not fit is named":                                 {[]domain.Machine{full("m1", 3, 1)}, []domain.QueuedTask{one, two, one}, 1, behind(two)},
		"slots 0 with a running task":                                          {[]domain.Machine{{ID: "m2", PubKey: []byte("k"), Holder: "r1", HeardAt: fresh, Running: 1}}, []domain.QueuedTask{one}, 1, taken("m2")},
		"an idle machine of unknown slots beside one that waits behind a task": {[]domain.Machine{full("m1", 3, 2), {ID: "m2", PubKey: []byte("k"), Holder: "r1", HeardAt: fresh}}, []domain.QueuedTask{two}, 1, domain.Wait{}},
		"a busy machine of unknown slots beside one that waits behind a task":  {[]domain.Machine{full("m1", 3, 2), {ID: "m2", PubKey: []byte("k"), Holder: "r1", HeardAt: fresh, Running: 1}}, []domain.QueuedTask{two}, 1, behind(two)},
		"slots 0 and idle":                                                     {[]domain.Machine{{ID: "m1", PubKey: []byte("k"), Holder: "r1", HeardAt: fresh}}, []domain.QueuedTask{two}, 1, domain.Wait{}},
		"two machines, one full and one with room":                             {[]domain.Machine{full("m1", 3, 3), full("m2", 3, 1)}, []domain.QueuedTask{one}, 1, domain.Wait{}},
		"one waits behind a task, the other is full":                           {[]domain.Machine{full("m1", 3, 3), full("m2", 3, 2)}, []domain.QueuedTask{two}, 1, behind(two)},
		"a machine that can take it beats one that waits":                      {[]domain.Machine{full("m1", 3, 2), full("m2", 3, 0)}, []domain.QueuedTask{two}, 1, domain.Wait{}},
		"no machine":                    {nil, []domain.QueuedTask{two}, 1, domain.Wait{Kind: domain.WaitNoMachine}},
		"a machine that can link again": {[]domain.Machine{{ID: "h1", PubKey: []byte("k"), HeardAt: now.Add(-30 * time.Second)}}, []domain.QueuedTask{two}, 1, domain.Wait{Kind: domain.WaitReconnecting, Machines: []domain.RunnerID{"h1"}}},
		"draining":                      {[]domain.Machine{draining, offline}, []domain.QueuedTask{two}, 1, domain.Wait{Kind: domain.WaitDraining}},
		"a short host":                  {[]domain.Machine{short}, []domain.QueuedTask{two}, 1, domain.Wait{Kind: domain.WaitHostShort, Machines: []domain.RunnerID{"s1"}}},
		"a short host beside a busy one stays a short host": {[]domain.Machine{short, full("m1", 3, 2)}, []domain.QueuedTask{two}, 1, domain.Wait{Kind: domain.WaitHostShort, Machines: []domain.RunnerID{"s1"}}},
	} {
		if got := domain.QueuedWaitOf(c.ms, c.ahead, c.slots, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestWaitInQueueReadsTheTasksAheadAndLeavesATaskNotQueuedToWaitOf(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	m := domain.Machine{ID: "m1", PubKey: []byte("k"), Holder: "r1", HeardAt: now.Add(-time.Second), Slots: 3, Held: 2, Running: 1}
	queue := []domain.QueuedTask{{ID: "e", Slots: 2}, {ID: "t", Slots: 1}, {ID: "u", Slots: 1}}
	if got := domain.WaitInQueue([]domain.Machine{m}, queue, "t", 1, now); got.Kind != domain.WaitBehindQueued || got.First.ID != "e" {
		t.Errorf("t is third, behind e: %+v", got)
	}
	if got := domain.WaitInQueue([]domain.Machine{m}, queue, "e", 2, now); got.Kind != domain.WaitSlotsTaken {
		t.Errorf("e is first and its 2 slots are not free: %+v", got)
	}
	if got := domain.WaitInQueue([]domain.Machine{m}, queue, "z", 1, now); got.Kind != domain.WaitSlotsTaken {
		t.Errorf("a task not queued reads as WaitOf, slots taken: %+v", got)
	}
}

func TestOnlyALinkedMachineWhoseHostIsShortOfNothingTakesOrHoldsAQueuedTask(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	linked := func(id string, slots, held int) domain.Machine {
		return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), Holder: "r1", HeardAt: now.Add(-time.Second), Slots: slots, Held: held, Running: min(held, 1)}
	}
	two := domain.QueuedTask{ID: "2039", Slots: 2}
	taken := domain.Wait{Kind: domain.WaitSlotsTaken, Busy: []domain.RunnerID{"m1"}}
	short := linked("s2", 3, 2)
	short.Short = domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "s2 has under 2 processors free"}
	offline := domain.Machine{ID: "o2", PubKey: []byte("k"), HeardAt: now.Add(-time.Hour), Slots: 3}
	draining := linked("d1", 3, 0)
	draining.DrainingSince = now.Add(-time.Hour)
	for name, c := range map[string]struct {
		ms   []domain.Machine
		want domain.Wait
	}{
		"a short host with a free slot holds no task behind a queued one": {[]domain.Machine{linked("m1", 2, 0), short}, domain.Wait{}},
		"an offline machine with free slots takes no task":                {[]domain.Machine{linked("m1", 3, 3), offline}, taken},
		"a draining machine with free slots takes no task":                {[]domain.Machine{linked("m1", 3, 3), draining}, taken},
	} {
		if got := domain.QueuedWaitOf(c.ms, []domain.QueuedTask{two}, 1, now); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
