package machine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// machineStore is the machine's Store with one machine row, or none when gone is set.
type machineStore struct {
	readStore
	row  domain.Machine
	gone bool
}

func (s machineStore) Machine(_ context.Context, id domain.RunnerID) (domain.Machine, error) {
	if s.gone {
		return domain.Machine{}, domain.ErrNotFound
	}
	m := s.row
	m.ID = id
	return m, nil
}

func termHolderOf(t *testing.T, row domain.Machine, gone bool) (string, error) {
	t.Helper()
	k := newKeepRig(t)
	k.taskOn("7")
	c := NewControl(ControlConfig{Store: machineStore{readStore: readStore{mem: k.mem}, row: row, gone: gone}, Tasks: k.svc, Clock: k.clock, Holder: "http://10.0.0.1:8080", Log: k.h.log})
	holder, here, err := c.TermHolder(context.Background(), "7")
	if here {
		t.Fatal("no replica holds the link in this test")
	}
	return holder, err
}

// While no replica holds the machine's link fresh, as during a deploy, the running task's session is still there: the
// terminal is told the link is moving, which is no live session for now.
func TestATerminalOfAMachineNoReplicaHoldsFreshSaysTheLinkIsMoving(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	for name, row := range map[string]domain.Machine{
		"no holder":                   {},
		"stale holder":                {Holder: "http://10.0.0.9:8080", HeardAt: now.Add(-2 * HolderFresh)},
		"this replica, link not held": {Holder: "http://10.0.0.1:8080", HeardAt: now},
	} {
		_, err := termHolderOf(t, row, false)
		if !errors.Is(err, domain.ErrLinkMoving) || !errors.Is(err, domain.ErrNoSession) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestATerminalOfAGoneMachineHasNoSessionAndNoLinkToWaitFor(t *testing.T) {
	_, err := termHolderOf(t, domain.Machine{}, true)
	if !errors.Is(err, domain.ErrNoSession) || errors.Is(err, domain.ErrLinkMoving) {
		t.Errorf("got %v", err)
	}
}

func TestATerminalOfAMachineAnotherReplicaHoldsFreshGoesThere(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	holder, err := termHolderOf(t, domain.Machine{Holder: "http://10.0.0.9:8080", HeardAt: now}, false)
	if err != nil || holder != "http://10.0.0.9:8080" {
		t.Errorf("got %q %v", holder, err)
	}
}
