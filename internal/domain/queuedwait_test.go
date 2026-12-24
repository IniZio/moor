package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var waitNow = time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

// roomed is a live machine whose link stored room, or none when room is nil.
func roomed(id string, room *domain.Room) domain.Machine {
	return domain.Machine{ID: domain.RunnerID(id), PubKey: []byte("k"), Holder: "r1", HeardAt: waitNow.Add(-time.Second), Room: room}
}

// saying is the placement of the queued task t that a machine gives: one verdict, or none when it starts t.
func saying(says map[domain.RunnerID]*domain.PlaceVerdict) func(domain.Machine) domain.Placement {
	return func(m domain.Machine) domain.Placement {
		p := domain.Placement{Waits: map[domain.TaskID]domain.PlaceVerdict{}}
		if v := says[m.ID]; v != nil {
			p.Waits["t"] = *v
		} else {
			p.Starts = []domain.TaskID{"t"}
		}
		return p
	}
}

func verdict(k domain.WaitKind, tasks ...domain.TaskID) *domain.PlaceVerdict {
	return &domain.PlaceVerdict{Kind: k, Tasks: tasks}
}

func ids(s ...string) []domain.RunnerID {
	out := make([]domain.RunnerID, len(s))
	for i, id := range s {
		out[i] = domain.RunnerID(id)
	}
	return out
}

func TestQueuedWaitReadsTheRoomOfALiveMachineOnlyAndFallsBackToWhatCouldLinkWhenNoneIsLive(t *testing.T) {
	room := &domain.Room{Slots: 3}
	updating := verdict(domain.WaitUpdating)
	draining := roomed("d1", &domain.Room{Slots: 3, Draining: true})
	draining.DrainingSince = waitNow.Add(-time.Hour)
	stale := roomed("s1", room)
	stale.HeardAt = waitNow.Add(-2 * time.Minute)
	dropped := roomed("p1", room)
	dropped.Holder = ""
	revoked := roomed("x1", room)
	revoked.RevokedAt = waitNow.Add(-time.Hour)
	joining := domain.Machine{ID: "j1", Room: room}
	for name, c := range map[string]struct {
		ms   []domain.Machine
		says map[domain.RunnerID]*domain.PlaceVerdict
		want domain.Wait
	}{
		"no machine":                          {nil, nil, domain.Wait{Kind: domain.WaitNoMachine}},
		"a machine whose link is gone":        {[]domain.Machine{dropped}, map[domain.RunnerID]*domain.PlaceVerdict{"p1": updating}, domain.Wait{Kind: domain.WaitReconnecting, Machines: ids("p1")}},
		"a machine not heard for two minutes": {[]domain.Machine{stale}, map[domain.RunnerID]*domain.PlaceVerdict{"s1": updating}, domain.Wait{Kind: domain.WaitNoMachine}},
		"a revoked and a joining machine":     {[]domain.Machine{revoked, joining}, map[domain.RunnerID]*domain.PlaceVerdict{"x1": updating, "j1": updating}, domain.Wait{Kind: domain.WaitNoMachine}},
		"a machine that can link again": {[]domain.Machine{func() domain.Machine {
			m := roomed("h1", room)
			m.Holder = ""
			m.HeardAt = waitNow.Add(-30 * time.Second)
			return m
		}()}, nil, domain.Wait{Kind: domain.WaitReconnecting, Machines: ids("h1")}},
		"a draining machine whose link is gone": {[]domain.Machine{func() domain.Machine {
			m := roomed("d2", room)
			m.Holder = ""
			m.DrainingSince = waitNow.Add(-time.Hour)
			return m
		}()}, nil, domain.Wait{Kind: domain.WaitDraining}},
		"a live machine with no room":                    {[]domain.Machine{roomed("m1", nil)}, nil, domain.Wait{}},
		"an update beside a machine that would start it": {[]domain.Machine{roomed("m1", room), roomed("m2", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": updating}, domain.Wait{}},
		"a live machine that would start it":             {[]domain.Machine{roomed("m1", room)}, nil, domain.Wait{}},
		"a live draining machine says draining":          {[]domain.Machine{draining}, map[domain.RunnerID]*domain.PlaceVerdict{"d1": verdict(domain.WaitDraining)}, domain.Wait{Kind: domain.WaitDraining, Machines: ids("d1")}},
		"a live machine beside a stale one":              {[]domain.Machine{stale, roomed("m1", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": updating, "s1": verdict(domain.WaitSlotsTaken, "9")}, domain.Wait{Kind: domain.WaitUpdating, Machines: ids("m1")}},
	} {
		if got := domain.QueuedWait(c.ms, waitNow, "t", 1, saying(c.says)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestQueuedWaitSaysEachKindOfVerdictAlone(t *testing.T) {
	room := &domain.Room{Slots: 3}
	small := &domain.PlaceVerdict{Kind: domain.WaitMachineSmall, Slots: 3}
	other := &domain.PlaceVerdict{Kind: domain.WaitOtherMachine, Machine: "b2"}
	old := &domain.PlaceVerdict{Kind: domain.WaitRunnerOld, Detail: "m1's runner speaks protocol 8; this task has its prompt typed, which needs 9"}
	short := &domain.PlaceVerdict{Kind: domain.WaitHostShort, Phase: domain.PhaseLowCPU, Detail: "m1 has under 2 processors free"}
	for name, c := range map[string]struct {
		v    *domain.PlaceVerdict
		want domain.Wait
	}{
		"updating":          {verdict(domain.WaitUpdating), domain.Wait{Kind: domain.WaitUpdating, Machines: ids("m1")}},
		"draining":          {verdict(domain.WaitDraining), domain.Wait{Kind: domain.WaitDraining, Machines: ids("m1")}},
		"host short":        {short, domain.Wait{Kind: domain.WaitHostShort, Machines: ids("m1")}},
		"slots taken":       {verdict(domain.WaitSlotsTaken, "7", "9"), domain.Wait{Kind: domain.WaitSlotsTaken, Busy: ids("m1"), Holders: []domain.TaskID{"7", "9"}}},
		"behind queued":     {&domain.PlaceVerdict{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"5"}, Slots: 2}, domain.Wait{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"5"}, First: domain.QueuedTask{ID: "5", Slots: 2}}},
		"behind a wake":     {&domain.PlaceVerdict{Kind: domain.WaitBehindWake, Tasks: []domain.TaskID{"2062"}, Slots: 2}, domain.Wait{Kind: domain.WaitBehindWake, Tasks: []domain.TaskID{"2062"}}},
		"machine too small": {small, domain.Wait{Kind: domain.WaitMachineSmall, Machines: ids("m1"), Slots: 4}},
		"another machine":   {other, domain.Wait{Kind: domain.WaitOtherMachine, Machines: ids("b2")}},
		"an old runner":     {old, domain.Wait{Kind: domain.WaitRunnerOld, Machines: ids("m1"), Detail: old.Detail}},
	} {
		got := domain.QueuedWait([]domain.Machine{roomed("m1", room)}, waitNow, "t", 4, saying(map[domain.RunnerID]*domain.PlaceVerdict{"m1": c.v}))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestQueuedWaitLeavesOutAMachineThatCanNeverTakeTheTaskWhileAnotherCan(t *testing.T) {
	room := &domain.Room{Slots: 3}
	small, other, old := verdict(domain.WaitMachineSmall), verdict(domain.WaitOtherMachine), verdict(domain.WaitRunnerOld)
	taken := verdict(domain.WaitSlotsTaken, "7")
	for name, c := range map[string]struct {
		ms   []domain.Machine
		says map[domain.RunnerID]*domain.PlaceVerdict
		want domain.Wait
	}{
		"a small machine beside one whose slots are taken": {[]domain.Machine{roomed("m1", room), roomed("m2", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": small, "m2": taken}, domain.Wait{Kind: domain.WaitSlotsTaken, Busy: ids("m2"), Holders: []domain.TaskID{"7"}}},
		"another machine's prepare beside an update":       {[]domain.Machine{roomed("m1", room), roomed("m2", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": other, "m2": verdict(domain.WaitUpdating)}, domain.Wait{Kind: domain.WaitUpdating, Machines: ids("m2")}},
		"an old runner beside a draining machine":          {[]domain.Machine{roomed("m1", room), roomed("m2", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": old, "m2": verdict(domain.WaitDraining)}, domain.Wait{Kind: domain.WaitDraining, Machines: ids("m2")}},
		"a small machine beside one with no room":          {[]domain.Machine{roomed("m1", room), roomed("m2", nil)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": small}, domain.Wait{}},
		"a small machine beside one that starts it":        {[]domain.Machine{roomed("m1", room), roomed("m2", room)}, map[domain.RunnerID]*domain.PlaceVerdict{"m1": small}, domain.Wait{}},
	} {
		if got := domain.QueuedWait(c.ms, waitNow, "t", 4, saying(c.says)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestQueuedWaitTakesTheFirstKindInTheOrderOfTheRestWhenSeveralMachinesSayOne(t *testing.T) {
	room := &domain.Room{Slots: 3}
	order := []*domain.PlaceVerdict{
		verdict(domain.WaitUpdating),
		{Kind: domain.WaitHostShort, Phase: domain.PhaseLowCPU, Detail: "short"},
		{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"5"}, Slots: 2},
		{Kind: domain.WaitBehindWake, Tasks: []domain.TaskID{"6"}},
		verdict(domain.WaitSlotsTaken, "7"),
		verdict(domain.WaitDraining),
	}
	for i := 0; i+1 < len(order); i++ {
		for _, names := range [][2]string{{"m1", "m2"}, {"m2", "m1"}} {
			ms := []domain.Machine{roomed("m1", room), roomed("m2", room)}
			says := map[domain.RunnerID]*domain.PlaceVerdict{domain.RunnerID(names[0]): order[i], domain.RunnerID(names[1]): order[i+1]}
			if got := domain.QueuedWait(ms, waitNow, "t", 1, saying(says)); got.Kind != order[i].Kind {
				t.Errorf("%s on %s and %s on %s: got %s", order[i].Kind, names[0], order[i+1].Kind, names[1], got.Kind)
			}
		}
	}
}

func TestQueuedWaitTakesTheFirstOfAnOldRunnerASmallMachineAndAnotherMachineWhenNoneCanTakeTheTask(t *testing.T) {
	room := &domain.Room{Slots: 3}
	small := &domain.PlaceVerdict{Kind: domain.WaitMachineSmall, Slots: 3}
	other := &domain.PlaceVerdict{Kind: domain.WaitOtherMachine, Machine: "b2"}
	old := &domain.PlaceVerdict{Kind: domain.WaitRunnerOld, Detail: "old"}
	ms := []domain.Machine{roomed("m1", room), roomed("m2", room), roomed("m3", room)}
	for name, c := range map[string]struct {
		says map[domain.RunnerID]*domain.PlaceVerdict
		want domain.Wait
	}{
		"all three":               {map[domain.RunnerID]*domain.PlaceVerdict{"m1": other, "m2": small, "m3": old}, domain.Wait{Kind: domain.WaitRunnerOld, Machines: ids("m3"), Detail: "old"}},
		"a small one and another": {map[domain.RunnerID]*domain.PlaceVerdict{"m1": other, "m2": small, "m3": other}, domain.Wait{Kind: domain.WaitMachineSmall, Machines: ids("m2"), Slots: 4}},
		"another machine alone":   {map[domain.RunnerID]*domain.PlaceVerdict{"m1": other, "m2": other, "m3": other}, domain.Wait{Kind: domain.WaitOtherMachine, Machines: ids("b2")}},
	} {
		if got := domain.QueuedWait(ms, waitNow, "t", 4, saying(c.says)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestQueuedWaitMergesTheVerdictsOfTheWinningKindWithTasksAndMachinesInIDOrder(t *testing.T) {
	room := &domain.Room{Slots: 3}
	ms := []domain.Machine{roomed("m3", room), roomed("m1", room), roomed("m2", room)}
	taken := map[domain.RunnerID]*domain.PlaceVerdict{"m1": verdict(domain.WaitSlotsTaken, "9", "12"), "m2": verdict(domain.WaitSlotsTaken, "12", "7"), "m3": verdict(domain.WaitSlotsTaken, "9")}
	want := domain.Wait{Kind: domain.WaitSlotsTaken, Busy: ids("m1", "m2", "m3"), Holders: []domain.TaskID{"7", "9", "12"}}
	if got := domain.QueuedWait(ms, waitNow, "t", 1, saying(taken)); !reflect.DeepEqual(got, want) {
		t.Errorf("slots taken on three machines: got %+v, want %+v", got, want)
	}
	behind := map[domain.RunnerID]*domain.PlaceVerdict{
		"m1": {Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"15"}, Slots: 3}, "m2": {Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"9"}, Slots: 2}, "m3": {Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"15"}, Slots: 3},
	}
	want = domain.Wait{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"9", "15"}, First: domain.QueuedTask{ID: "9", Slots: 2}}
	if got := domain.QueuedWait(ms, waitNow, "t", 1, saying(behind)); !reflect.DeepEqual(got, want) {
		t.Errorf("behind queued tasks on three machines: got %+v, want %+v", got, want)
	}
	updating := map[domain.RunnerID]*domain.PlaceVerdict{"m3": verdict(domain.WaitUpdating), "m1": verdict(domain.WaitUpdating), "m2": verdict(domain.WaitSlotsTaken, "7")}
	want = domain.Wait{Kind: domain.WaitUpdating, Machines: ids("m1", "m3"), Busy: ids("m2")}
	if got := domain.QueuedWait(ms, waitNow, "t", 1, saying(updating)); !reflect.DeepEqual(got, want) {
		t.Errorf("two machines updating and a full one: got %+v, want %+v", got, want)
	}
}

// The verdicts come from Place on the room each machine stored, as the page reads them.
func TestQueuedWaitWordsTheQueueAsPlaceDecidesItOnTheStoredRoom(t *testing.T) {
	// One machine of 3 slots whose task 1 holds 2, with the older queued task of 2 and the newer one of 1.
	room := &domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"1"}}
	queue := []domain.PlaceTask{{ID: "2", Slots: 2}, {ID: "3", Slots: 1}}
	place := func(m domain.Machine) domain.Placement { return domain.Place(m.ID, *m.Room, queue).HeldBack(m.Short) }
	ms := []domain.Machine{roomed("m1", room)}
	if got, want := domain.QueuedWait(ms, waitNow, "2", 2, place), (domain.Wait{Kind: domain.WaitSlotsTaken, Busy: ids("m1"), Holders: []domain.TaskID{"1"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the older task: got %+v, want %+v", got, want)
	}
	if got, want := domain.QueuedWait(ms, waitNow, "3", 1, place), (domain.Wait{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"2"}, First: domain.QueuedTask{ID: "2", Slots: 2}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the newer task: got %+v, want %+v", got, want)
	}
	ms[0].Short = domain.HostShort{Phase: domain.PhaseLowCPU, Detail: "m1 has under 2 processors free"}
	if got, want := domain.QueuedWait(ms, waitNow, "3", 1, place), (domain.Wait{Kind: domain.WaitHostShort, Machines: ids("m1")}); !reflect.DeepEqual(got, want) {
		t.Errorf("on a short host: got %+v, want %+v", got, want)
	}
}
