package machine

import (
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// boxUse is the slots taken on a host whose number counts Boxes: each Box made or running takes one, and a live task
// with one takes what its saved task declares when that is more.
type boxUse struct {
	of    map[domain.TaskID]int
	up    map[domain.TaskID][]domain.BoxName
	taken int
	// wakes is the slots that tasks to be woken wait for. No first Box takes those.
	wakes   int
	holders []domain.TaskID
	boxes   []domain.BoxHolder
}

func useOf(on []domain.Task, listed []wire.ListedTask, held []domain.Box, granted map[boxKey]*grant) boxUse {
	u := boxUse{of: map[domain.TaskID]int{}, up: map[domain.TaskID][]domain.BoxName{}}
	tasks := map[domain.TaskID]domain.Task{}
	for _, t := range on {
		tasks[t.ID] = t
	}
	for _, lt := range listed {
		id := domain.TaskID(lt.Task)
		u.add(id, runningBoxes(lt)...)
		if t, live := tasks[id]; live && !t.HoldsNoSlot() {
			u.add(id, pausedBoxes(lt)...)
		}
	}
	for k := range granted {
		u.add(k.task, k.name)
	}
	for id, up := range u.up {
		t, live := tasks[id]
		switch {
		case domain.IsHeldBox(id), t.InBox != "":
		case live && !t.HoldsNoSlot():
			u.hold(id, max(t.Slots(), len(up)))
		default:
			u.hold(id, len(up))
		}
	}
	slices.Sort(u.holders)
	u.addHeld(held)
	return u
}

func (u *boxUse) add(id domain.TaskID, names ...domain.BoxName) {
	for _, n := range names {
		if !slices.Contains(u.up[id], n) {
			u.up[id] = append(u.up[id], n)
		}
	}
}

func (u *boxUse) hold(id domain.TaskID, slots int) {
	u.of[id], u.taken, u.holders = slots, u.taken+slots, append(u.holders, id)
}

// addHeld counts the Boxes people hold by their rows, and one still up whose row is asleep or gone.
func (u *boxUse) addHeld(held []domain.Box) {
	counted := map[domain.TaskID]bool{}
	for _, b := range held {
		if b.State.TakesSlot() {
			counted[b.Key] = true
			u.boxes = append(u.boxes, domain.BoxHolder{Key: b.Key, Name: b.Name, Owner: b.Owner})
		}
	}
	u.taken += len(u.boxes)
	for id := range u.up {
		if domain.IsHeldBox(id) && !counted[id] {
			u.taken++
		}
	}
}

// wakeAdds is the slots a wake takes more: those of the Boxes it wakes, and none for a task with no Box asleep.
func (u *boxUse) wakeAdds(w wakeLine, paused []domain.BoxName) int {
	if w.box != "" {
		return 1
	}
	if len(paused) == 0 {
		return 0
	}
	all := slices.Clone(paused)
	for _, n := range u.up[w.t.ID] {
		if !slices.Contains(all, n) {
			all = append(all, n)
		}
	}
	return max(max(w.t.Slots(), len(all))-u.of[w.t.ID], 0)
}
