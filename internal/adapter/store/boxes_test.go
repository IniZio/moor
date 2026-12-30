package store

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskKeepsTheBoxesItsSavedTaskSaysAndZeroWhenItSaysNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	two := newTask("two", "r1")
	two.Boxes = 2
	mustCreate(t, s, two)
	mustCreate(t, s, newTask("zero", "r2"))
	for id, want := range map[string]int{"two": 2, "zero": 0} {
		if got, err := s.Load(ctx, domain.TaskID(id)); err != nil || got.Boxes != want {
			t.Errorf("task %s read with %d boxes, %v, want %d", id, got.Boxes, err, want)
		}
	}
}
