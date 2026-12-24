package domain_test

import (
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func queuedOf(slots ...int) []domain.QueuedTask {
	var q []domain.QueuedTask
	for i, n := range slots {
		q = append(q, domain.QueuedTask{ID: domain.TaskID(string(rune('a' + i))), Slots: n})
	}
	return q
}

func TestCutQueueEndsAtTheFirstTaskTheFreeSlotsDoNotCover(t *testing.T) {
	for name, c := range map[string]struct {
		q         []domain.QueuedTask
		free      int
		fit       []domain.QueuedTask
		left      int
		blockedBy *domain.QueuedTask
	}{
		"nothing queued":                   {nil, 3, nil, 3, nil},
		"every task fits":                  {queuedOf(1, 1), 3, queuedOf(1, 1), 1, nil},
		"the free slots are all used":      {queuedOf(2, 1), 3, queuedOf(2, 1), 0, nil},
		"the first does not fit":           {queuedOf(2, 1), 1, nil, 1, &domain.QueuedTask{ID: "a", Slots: 2}},
		"a later one that would fit waits": {queuedOf(1, 2, 1), 2, queuedOf(1), 1, &domain.QueuedTask{ID: "b", Slots: 2}},
		"no free slot":                     {queuedOf(1), 0, nil, 0, &domain.QueuedTask{ID: "a", Slots: 1}},
		"free slots below zero":            {queuedOf(1), -1, nil, -1, &domain.QueuedTask{ID: "a", Slots: 1}},
	} {
		fit, left, end := domain.CutQueue(c.q, c.free)
		if len(fit) != 0 || len(c.fit) != 0 {
			if !reflect.DeepEqual(fit, c.fit) {
				t.Errorf("%s: fit %+v, want %+v", name, fit, c.fit)
			}
		}
		if left != c.left || !reflect.DeepEqual(end, c.blockedBy) {
			t.Errorf("%s: left %d and end %+v, want %d and %+v", name, left, end, c.left, c.blockedBy)
		}
	}
}

func TestAheadOfGivesTheTasksBeforeOneInTheQueue(t *testing.T) {
	q := queuedOf(1, 2, 1)
	if got, ok := domain.AheadOf(q, "c"); !ok || !reflect.DeepEqual(got, q[:2]) {
		t.Errorf("ahead of c: %+v, %v; want a and b", got, ok)
	}
	if got, ok := domain.AheadOf(q, "a"); !ok || len(got) != 0 {
		t.Errorf("ahead of a: %+v, %v; want none ahead, found", got, ok)
	}
	if _, ok := domain.AheadOf(q, "z"); ok {
		t.Errorf("a task not in the queue reported found")
	}
}
