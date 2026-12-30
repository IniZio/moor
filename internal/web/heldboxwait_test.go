package web

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// boxesFull is one linked machine whose slots a task and a held Box take, or the held Box alone.
type boxesFull struct {
	noMachines
	holders []domain.TaskID
}

func (b boxesFull) Machines(context.Context) ([]domain.Machine, error) {
	room := domain.Room{Slots: 2, Holders: b.holders, Boxes: []domain.BoxHolder{{Key: "box-3", Name: "api", Owner: "kai@example.com"}}}
	return []domain.Machine{stored("m1", "", room)}, nil
}

func TestAQueuedTaskBehindAHeldBoxNamesTheBoxInItsWait(t *testing.T) {
	for _, c := range []struct {
		holders []domain.TaskID
		want    string
		head    string
	}{
		{[]domain.TaskID{"12"}, "Queued for a free slot. Every host's slots are taken by #12 and Box api of kai.", "#12</a> and Box api of kai."},
		{nil, "Queued for a free slot. Every host's slots are taken by Box api of kai.", "taken by Box api of kai."},
	} {
		s := &server{deps: Deps{Tasks: parentTask{oneTask{t: queuedHolding(0)}}, Machines: boxesFull{holders: c.holders}}}
		v := s.waitsFor(context.Background(), queuedHolding(0))
		if v == nil || v.Line() != c.want {
			t.Errorf("holders %v: wait %+v, want %q", c.holders, v, c.want)
			continue
		}
		var b strings.Builder
		if err := waitHead(*v).Render(context.Background(), &b); err != nil || !strings.Contains(b.String(), c.head) {
			t.Errorf("holders %v: the head draws %q, %v, want it to hold %q", c.holders, b.String(), err, c.head)
		}
	}
}
