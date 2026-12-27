package inbound_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskATaskStartsIsWaitedOnAsItsStarterIs(t *testing.T) {
	for _, personWaits := range []bool{true, false} {
		w := newStartWorld("Project map")
		from := caller()
		from.PersonWaits = personWaits
		if _, err := w.start(from, "Project map", "map it"); err != nil || len(w.started) != 1 {
			t.Fatalf("start: %v, %d started", err, len(w.started))
		}
		in := w.started[0]
		if got := (domain.StartedFrom{By: in.By, ByPerson: in.ByPerson, Parent: in.Parent}).PersonWaits(); in.Parent == nil || in.Parent.ID != from.ID || got != personWaits {
			t.Errorf("a start by a task a person waits on (%v) gave parent %+v, person waits %v", personWaits, in.Parent, got)
		}
	}
}
