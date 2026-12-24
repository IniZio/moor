package domain_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type placeCase struct {
	name   string
	room   domain.Room
	queue  []domain.PlaceTask
	starts []domain.TaskID
	waits  map[domain.TaskID]domain.PlaceVerdict
}

func one(id domain.TaskID, slots int) domain.PlaceTask { return domain.PlaceTask{ID: id, Slots: slots} }

func room(free int, holders ...domain.TaskID) domain.Room {
	return domain.Room{Slots: 3, Free: free, Holders: holders}
}

var (
	ahead  = domain.PlaceTask{ID: "b", Slots: 1, BehindRun: "r0"}
	big    = one("b", 4)
	elsewh = domain.PlaceTask{ID: "b", Slots: 1, Prepares: "m2"}
	old    = domain.PlaceTask{ID: "b", Slots: 1, Lacks: "m1's runner speaks protocol 8; this task keeps a work tree per repository, which needs 9"}
)

func skipCase(name string, b domain.PlaceTask, v domain.PlaceVerdict) placeCase {
	return placeCase{name: name, room: room(1), queue: []domain.PlaceTask{b, one("n", 1)}, starts: []domain.TaskID{"n"}, waits: map[domain.TaskID]domain.PlaceVerdict{"b": v}}
}

func placeCases() []placeCase {
	wake := room(3)
	wake.Wake = &domain.QueuedTask{ID: "w1", Slots: 2}
	return []placeCase{
		{
			name: "updating", room: domain.Room{Slots: 3, Free: 3, Updating: true}, queue: []domain.PlaceTask{one("a", 1), big},
			waits: map[domain.TaskID]domain.PlaceVerdict{"a": {Kind: domain.WaitUpdating}, "b": {Kind: domain.WaitUpdating}},
		},
		{
			name: "draining", room: domain.Room{Slots: 3, Free: 3, Draining: true}, queue: []domain.PlaceTask{one("a", 1), big},
			waits: map[domain.TaskID]domain.PlaceVerdict{"a": {Kind: domain.WaitDraining}, "b": {Kind: domain.WaitDraining}},
		},
		skipCase("behind a run", ahead, domain.PlaceVerdict{Kind: domain.WaitBehindRun, Tasks: []domain.TaskID{"r0"}}),
		skipCase("too big", big, domain.PlaceVerdict{Kind: domain.WaitMachineSmall, Slots: 3}),
		skipCase("prepares another machine", elsewh, domain.PlaceVerdict{Kind: domain.WaitOtherMachine, Machine: "m2"}),
		skipCase("runner too old", old, domain.PlaceVerdict{Kind: domain.WaitRunnerOld, Detail: old.Lacks}),
		{
			name: "prepares this machine", room: room(1), queue: []domain.PlaceTask{{ID: "p", Slots: 1, Prepares: "m1"}, one("n", 1)},
			starts: []domain.TaskID{"p"}, waits: map[domain.TaskID]domain.PlaceVerdict{"n": {Kind: domain.WaitSlotsTaken, Tasks: []domain.TaskID{"p"}}},
		},
		{
			name: "full", room: room(0, "h1"), queue: []domain.PlaceTask{one("a", 1), one("b", 2)},
			waits: map[domain.TaskID]domain.PlaceVerdict{"a": {Kind: domain.WaitSlotsTaken, Tasks: []domain.TaskID{"h1"}}, "b": {Kind: domain.WaitSlotsTaken, Tasks: []domain.TaskID{"h1"}}},
		},
		{
			name: "behind a queued task", room: room(1), queue: []domain.PlaceTask{one("e", 2), one("t", 1)},
			waits: map[domain.TaskID]domain.PlaceVerdict{"e": {Kind: domain.WaitSlotsTaken}, "t": {Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"e"}, Slots: 2}},
		},
		{
			name: "what is left does not cover it", room: room(1), queue: []domain.PlaceTask{one("e", 2), one("t", 2)},
			waits: map[domain.TaskID]domain.PlaceVerdict{"e": {Kind: domain.WaitSlotsTaken}, "t": {Kind: domain.WaitSlotsTaken}},
		},
		{
			name: "both fit", room: room(3), queue: []domain.PlaceTask{one("a", 1), one("b", 1)},
			starts: []domain.TaskID{"a", "b"}, waits: map[domain.TaskID]domain.PlaceVerdict{},
		},
		freeTwo(),
		{
			name: "behind a wake", room: wake, queue: []domain.PlaceTask{one("a", 1), big, one("c", 1)},
			waits: map[domain.TaskID]domain.PlaceVerdict{
				"a": {Kind: domain.WaitBehindWake, Tasks: []domain.TaskID{"w1"}, Slots: 2},
				"b": {Kind: domain.WaitMachineSmall, Slots: 3},
				"c": {Kind: domain.WaitBehindWake, Tasks: []domain.TaskID{"w1"}, Slots: 2},
			},
		},
	}
}

// ruleOrderCases are tasks and rooms that meet two rules at once, which the earlier rule wins.
func ruleOrderCases() []placeCase {
	both := domain.Room{Slots: 3, Free: 3, Updating: true, Draining: true}
	prepares := domain.PlaceTask{ID: "b", Slots: 1, Prepares: "m2", Lacks: old.Lacks}
	return []placeCase{
		{
			name: "updating and draining", room: both, queue: []domain.PlaceTask{one("a", 1), big},
			waits: map[domain.TaskID]domain.PlaceVerdict{"a": {Kind: domain.WaitUpdating}, "b": {Kind: domain.WaitUpdating}},
		},
		skipCase("behind a run and too big", domain.PlaceTask{ID: "b", Slots: 4, BehindRun: "r0"}, domain.PlaceVerdict{Kind: domain.WaitBehindRun, Tasks: []domain.TaskID{"r0"}}),
		skipCase("too big and prepares another machine", domain.PlaceTask{ID: "b", Slots: 4, Prepares: "m2"}, domain.PlaceVerdict{Kind: domain.WaitMachineSmall, Slots: 3}),
		skipCase("prepares another machine and runner too old", prepares, domain.PlaceVerdict{Kind: domain.WaitOtherMachine, Machine: "m2"}),
	}
}

func freeTwo() placeCase {
	return placeCase{
		name: "free two", room: room(2, "h1"), queue: []domain.PlaceTask{one("a", 1), one("e", 2), one("t", 1)},
		starts: []domain.TaskID{"a"}, waits: map[domain.TaskID]domain.PlaceVerdict{
			"e": {Kind: domain.WaitSlotsTaken, Tasks: []domain.TaskID{"h1", "a"}},
			"t": {Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"e"}, Slots: 2},
		},
	}
}

func TestPlaceGivesEachQueuedTaskAStartOrOneVerdict(t *testing.T) {
	t.Parallel()
	for _, c := range append(placeCases(), ruleOrderCases()...) {
		got := domain.Place("m1", c.room, c.queue)
		if !slices.Equal(got.Starts, c.starts) {
			t.Errorf("%s: starts %v, want %v", c.name, got.Starts, c.starts)
		}
		if !reflect.DeepEqual(got.Waits, c.waits) {
			t.Errorf("%s: waits %+v, want %+v", c.name, got.Waits, c.waits)
		}
	}
}

func TestAShortHostHoldsBackEveryStartAndSlotVerdictButNotATaskItCouldNeverTake(t *testing.T) {
	t.Parallel()
	short := domain.HostShort{Phase: domain.PhaseLowMemory, Detail: "m1 has under 4 GiB available"}
	held := domain.PlaceVerdict{Kind: domain.WaitHostShort, Phase: short.Phase, Detail: short.Detail}
	c := freeTwo()
	got := domain.Place("m1", c.room, append(c.queue, big)).HeldBack(short)
	want := map[domain.TaskID]domain.PlaceVerdict{"a": held, "e": held, "t": held, "b": {Kind: domain.WaitMachineSmall, Slots: 3}}
	if len(got.Starts) != 0 || !reflect.DeepEqual(got.Waits, want) {
		t.Fatalf("held back: starts %v, waits %+v, want none and %+v", got.Starts, got.Waits, want)
	}
}

func TestAShortHostHoldsBackTheTasksBehindAWakeThatDoesNotFitAndStillNamesATaskItCouldNeverTake(t *testing.T) {
	t.Parallel()
	short := domain.HostShort{Phase: domain.PhaseLowMemory, Detail: "m1 has under 4 GiB available"}
	held := domain.PlaceVerdict{Kind: domain.WaitHostShort, Phase: short.Phase, Detail: short.Detail}
	r := room(3)
	r.Wake = &domain.QueuedTask{ID: "w1", Slots: 2}
	got := domain.Place("m1", r, []domain.PlaceTask{one("a", 1), big, one("c", 1)}).HeldBack(short)
	want := map[domain.TaskID]domain.PlaceVerdict{"a": held, "b": {Kind: domain.WaitMachineSmall, Slots: 3}, "c": held}
	if len(got.Starts) != 0 || !reflect.DeepEqual(got.Waits, want) {
		t.Fatalf("held back behind a wake: starts %v, waits %+v, want none and %+v", got.Starts, got.Waits, want)
	}
}
