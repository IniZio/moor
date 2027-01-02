package domain

import "slices"

// Room is what one machine can take now, as its link last said.
type Room struct {
	Slots    int // what the host runs, as EffectiveSlots says
	Free     int // slots left after the holders and the tasks that wake now
	Taken    int
	Holders  []TaskID // the tasks whose slots are taken, woken and just claimed ones included
	Boxes    []BoxHolder
	Wake     *QueuedTask // the waking task whose slots do not fit, nil when none
	ByBox    bool
	Asks     []QueuedTask
	Updating bool
	Draining bool
	Proto    int  // the runner's protocol
	Typed    bool // whether this portal types a task's prompt, which an old runner cannot take
}

// Takes tells whether Place could start a queued task in the room. While it cannot, a pass need not read the queue.
func (r Room) Takes() bool {
	_, shut := r.shut()
	return !shut && (r.ByBox || r.TakesBox())
}

// TakesBox tells whether the room takes a new Box that no task asked for: a free slot no task waits for already.
func (r Room) TakesBox() bool {
	_, shut := r.shut()
	return !shut && r.Free > 0 && r.Wake == nil && len(r.Asks) == 0
}

// atStart is the slots a task that holds slots takes in the room from its start.
func (r Room) atStart(slots int) int {
	if r.ByBox {
		return 0
	}
	return slots
}

func (r Room) Same(o Room) bool {
	if (r.Wake == nil) != (o.Wake == nil) || r.Wake != nil && *r.Wake != *o.Wake {
		return false
	}
	return r.Slots == o.Slots && r.Free == o.Free && r.Taken == o.Taken && slices.Equal(r.Holders, o.Holders) && slices.Equal(r.Boxes, o.Boxes) &&
		r.ByBox == o.ByBox && slices.Equal(r.Asks, o.Asks) && r.Updating == o.Updating && r.Draining == o.Draining && r.Proto == o.Proto && r.Typed == o.Typed
}

// Claimed is the room once a link claimed the queued task id of slots slots: it is a holder, and its slots are not free,
// unless a task takes none at its start.
func (r Room) Claimed(id TaskID, slots int) Room {
	if r.ByBox {
		return r
	}
	r.Holders = append(slices.Clone(r.Holders), id)
	r.Free = max(r.Free-slots, 0)
	r.Taken += slots
	return r
}

// PlaceTask is a queued task as placement weighs it.
type PlaceTask struct {
	ID        TaskID
	Slots     int
	BehindRun TaskID
	Prepares  RunnerID
	Lacks     string
}

// PlaceVerdict is why one machine does not start a queued task.
type PlaceVerdict struct {
	Kind    WaitKind
	Tasks   []TaskID
	Boxes   []BoxHolder
	Slots   int
	Machine RunnerID
	Phase   string
	Detail  string
}

// Placement is what one machine does with the head of the queue: the tasks it starts, and a verdict for each other.
type Placement struct {
	Starts []TaskID
	Waits  map[TaskID]PlaceVerdict
}

// walkedOut is the kinds that take one task out of the walk while the tasks after it are still offered.
var walkedOut = map[WaitKind]bool{WaitBehindRun: true, WaitMachineSmall: true, WaitOtherMachine: true, WaitRunnerOld: true}

// forSlots is the kinds of a task the walk reached that waits for slots, which a short host holds back too.
var forSlots = map[WaitKind]bool{WaitBehindWake: true, WaitSlotsTaken: true, WaitBehindQueued: true}

// Place decides what machine id does with queue, in queue order, in room. A task gets at most one verdict, and a task it
// starts gets none.
func Place(id RunnerID, room Room, queue []PlaceTask) Placement {
	p := Placement{Waits: map[TaskID]PlaceVerdict{}}
	if k, shut := room.shut(); shut {
		for _, t := range queue {
			p.Waits[t.ID] = PlaceVerdict{Kind: k}
		}
		return p
	}
	var walk []QueuedTask
	for _, t := range queue {
		if v, out := walkOut(id, room, t); out {
			p.Waits[t.ID] = v
			continue
		}
		walk = append(walk, QueuedTask{ID: t.ID, Slots: room.atStart(t.Slots)})
	}
	if room.Wake != nil && !room.ByBox {
		for _, t := range walk {
			p.Waits[t.ID] = PlaceVerdict{Kind: WaitBehindWake, Tasks: []TaskID{room.Wake.ID}, Slots: room.Wake.Slots}
		}
		return p
	}
	p.walk(room, walk)
	return p
}

// walk starts the head of the walk the free slots cover, as CutQueue cuts it, and gives the rest a verdict.
func (p *Placement) walk(room Room, walk []QueuedTask) {
	fit, left, end := CutQueue(walk, room.Free)
	for _, t := range fit {
		p.Starts = append(p.Starts, t.ID)
	}
	for _, t := range walk[len(fit):] {
		if t.ID == end.ID || t.Slots > left {
			p.Waits[t.ID] = PlaceVerdict{Kind: WaitSlotsTaken, Tasks: append(slices.Clone(room.Holders), p.Starts...), Boxes: room.Boxes}
			continue
		}
		p.Waits[t.ID] = PlaceVerdict{Kind: WaitBehindQueued, Tasks: []TaskID{end.ID}, Slots: end.Slots}
	}
}

// shut is the kind every queued task waits for when the machine takes none at all.
func (r Room) shut() (WaitKind, bool) {
	switch {
	case r.Updating:
		return WaitUpdating, true
	case r.Draining:
		return WaitDraining, true
	}
	return "", false
}

// walkOut is the verdict of a task machine id never starts as things are, whatever its free slots.
func walkOut(id RunnerID, room Room, t PlaceTask) (PlaceVerdict, bool) {
	switch {
	case t.BehindRun != "":
		return PlaceVerdict{Kind: WaitBehindRun, Tasks: []TaskID{t.BehindRun}}, true
	case t.Slots > room.Slots:
		return PlaceVerdict{Kind: WaitMachineSmall, Slots: room.Slots}, true
	case t.Prepares != "" && t.Prepares != id:
		return PlaceVerdict{Kind: WaitOtherMachine, Machine: t.Prepares}, true
	case t.Lacks != "":
		return PlaceVerdict{Kind: WaitRunnerOld, Detail: t.Lacks}, true
	}
	return PlaceVerdict{}, false
}

// Skipped is how many tasks the placement took out of the walk.
func (p Placement) Skipped() int {
	n := 0
	for _, v := range p.Waits {
		if walkedOut[v.Kind] {
			n++
		}
	}
	return n
}

// HeldBack is the placement on a host short of something: nothing starts, and every task that would start or waits for
// slots waits for the host. A host short of nothing changes nothing.
func (p Placement) HeldBack(short HostShort) Placement {
	if short == (HostShort{}) {
		return p
	}
	held := PlaceVerdict{Kind: WaitHostShort, Phase: short.Phase, Detail: short.Detail}
	out := Placement{Waits: map[TaskID]PlaceVerdict{}}
	for id, v := range p.Waits {
		if forSlots[v.Kind] {
			v = held
		}
		out.Waits[id] = v
	}
	for _, id := range p.Starts {
		out.Waits[id] = held
	}
	return out
}
