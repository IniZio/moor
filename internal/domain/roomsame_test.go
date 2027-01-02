package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func fullRoom() domain.Room {
	return domain.Room{
		Slots: 4, Free: 1, Taken: 3, Holders: []domain.TaskID{"t1", "t2"}, Wake: &domain.QueuedTask{ID: "t3", Slots: 2},
		Updating: true, Draining: true, Proto: 9, Typed: true,
		ByBox: true, Asks: []domain.QueuedTask{{ID: "t5", Slots: 1}},
	}
}

func TestTwoRoomsAreTheSameOnlyWhenEveryFieldIs(t *testing.T) {
	rows := []struct {
		name string
		edit func(r *domain.Room)
	}{
		{"slots", func(r *domain.Room) { r.Slots = 5 }},
		{"free", func(r *domain.Room) { r.Free = 0 }},
		{"taken", func(r *domain.Room) { r.Taken = 5 }},
		{"another holder", func(r *domain.Room) { r.Holders = []domain.TaskID{"t1", "t9"} }},
		{"holders in another order", func(r *domain.Room) { r.Holders = []domain.TaskID{"t2", "t1"} }},
		{"no waking task", func(r *domain.Room) { r.Wake = nil }},
		{"another waking task", func(r *domain.Room) { r.Wake = &domain.QueuedTask{ID: "t4", Slots: 2} }},
		{"other slots of the waking task", func(r *domain.Room) { r.Wake = &domain.QueuedTask{ID: "t3", Slots: 3} }},
		{"updating", func(r *domain.Room) { r.Updating = false }},
		{"draining", func(r *domain.Room) { r.Draining = false }},
		{"proto", func(r *domain.Room) { r.Proto = 8 }},
		{"typed", func(r *domain.Room) { r.Typed = false }},
		{"counted by task", func(r *domain.Room) { r.ByBox = false }},
		{"another ask", func(r *domain.Room) { r.Asks = []domain.QueuedTask{{ID: "t6", Slots: 1}} }},
		{"no ask", func(r *domain.Room) { r.Asks = nil }},
	}
	a := fullRoom()
	if b := fullRoom(); !a.Same(b) || !b.Same(a) {
		t.Errorf("two equal rooms, each with its own waking task, are not the same: %+v and %+v", a, b)
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			b := fullRoom()
			row.edit(&b)
			if a.Same(b) || b.Same(a) {
				t.Errorf("rooms that differ in %s are the same: %+v and %+v", row.name, a, b)
			}
		})
	}
}
