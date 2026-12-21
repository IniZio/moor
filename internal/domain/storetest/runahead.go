package storetest

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// runAhead is the oldest live task of the same saved task and repository that was made before the task asked about, of
// any source, and none when no such task lives.
func runAhead(t *testing.T, s Subject) {
	mk := func(id domain.TaskID, rev domain.Revision, created int64, state domain.State, edit func(*domain.Task)) {
		task := evented(id, rev)
		task.CreatedAt, task.State = at(created), state
		if edit != nil {
			edit(&task)
		}
		create(t, s, task)
	}
	byTask := func(x *domain.Task) { x.Event.Source, x.Event.Group = domain.TaskSource, domain.EventGroup(x.ID) }
	mk("d", "r1", 1, domain.Done, nil)
	mk("e", "r2", 2, domain.Failed, nil)
	mk("f", "r3", 3, domain.Cancelled, nil)
	mk("g", "r4", 3, domain.Superseded, nil)
	mk("a", "r5", 4, domain.Running, nil)
	mk("j", "r6", 5, domain.Waiting, func(x *domain.Task) { x.Event.Source = "github" })
	mk("b", "r7", 6, domain.Queued, byTask)
	mk("c", "r8", 7, domain.Queued, byTask)
	mk("h", "r9", 1, domain.Running, func(x *domain.Task) { x.Repo.Path = "blog" })
	mk("i", "r10", 1, domain.Running, func(x *domain.Task) { x.Spec.Name = "nightly" })
	mk("k", "r11", 1, domain.Running, func(x *domain.Task) { x.Repo.Host = "other.example" })
	mk("m", "r12", 4, domain.Queued, func(x *domain.Task) { x.Event.Group = "same-time" })
	mk("n", "r13", 4, domain.Queued, func(x *domain.Task) { x.ID = "10"; x.Event.Group = "ten" })
	create(t, s, person("p"))
	want := map[domain.TaskID]domain.TaskID{"a": "", "j": "a", "b": "a", "c": "a", "h": "", "i": "", "k": "", "m": "a", "10": "a", "p": ""}
	for id, ahead := range want {
		got, found, err := s.Store.RunAhead(context.Background(), load(t, s, id))
		if err != nil || found != (ahead != "") || got.ID != ahead {
			t.Errorf("the run ahead of %s = %q, %v, %v, want %q", id, got.ID, found, err, ahead)
		}
	}
}
