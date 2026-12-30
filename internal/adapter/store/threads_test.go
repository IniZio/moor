package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

var slackThread = domain.ThreadKey{Surface: "slack", Ref: "T1/C1/1800000000.000100"}

func waitingOn(by domain.Person) domain.Thread {
	return domain.Thread{StartedBy: by, Line: &domain.MessageData{Role: domain.RolePerson, Text: "fix it", Origin: &domain.Origin{Surface: "Slack", Account: string(by)}}}
}

// heldThen runs first in a transaction that holds until second, run in another, has had time to block on it, and
// gives what second saw once first committed.
func heldThen[T any](t *testing.T, s *Store, first func(tx *Store) error, second func(tx *Store) T) T {
	t.Helper()
	ctx := context.Background()
	holding, release, firstDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		firstDone <- s.InTx(ctx, func(tx *Store) error {
			err := first(tx)
			close(holding)
			<-release
			return err
		})
	}()
	<-holding
	got := make(chan T, 1)
	go func() {
		_ = s.InTx(ctx, func(tx *Store) error { got <- second(tx); return nil })
	}()
	select {
	case <-got:
		close(release)
		t.Fatal("the second transaction went on while the first held the row, want it to wait for the commit")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	return <-got
}

func TestTwoOpensOfOneThreadAtOnceKeepTheFirstAndTheSecondReadsIt(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx, at := context.Background(), time.Unix(1_800_000_000, 0)
	type seen struct {
		opened bool
		th     domain.Thread
	}
	got := heldThen(t, s, func(tx *Store) error {
		ok, err := tx.OpenThread(ctx, slackThread, waitingOn("kai@example.com"), at)
		if !ok {
			t.Error("the first open did not open the thread")
		}
		return err
	}, func(tx *Store) seen {
		ok, err := tx.OpenThread(ctx, slackThread, waitingOn("mei@example.com"), at)
		if err != nil {
			t.Error(err)
		}
		th, _, err := tx.Thread(ctx, slackThread)
		if err != nil {
			t.Error(err)
		}
		return seen{ok, th}
	})
	if got.opened || got.th.StartedBy != "kai@example.com" || got.th.Line == nil || got.th.Line.Text != "fix it" {
		t.Errorf("the second open got %+v, want it refused and the first's thread read", got)
	}
}

func TestOnlyOneOfTwoStartsOfAWaitingThreadWins(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx, at := context.Background(), time.Unix(1_800_000_000, 0)
	for _, id := range []string{"1", "2"} {
		if _, err := s.Save(ctx, domain.TaskWrite{Task: newTask(id, domain.Revision("r"+id)), Create: true, Events: []domain.EventRow{{Task: domain.TaskID(id), Seq: 1, At: at, Kind: domain.KindNote}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.OpenThread(ctx, slackThread, waitingOn("kai@example.com"), at); err != nil {
		t.Fatal(err)
	}
	second := heldThen(t, s, func(tx *Store) error {
		ok, err := tx.StartThread(ctx, slackThread, "1")
		if !ok {
			t.Error("the first start did not take the waiting thread")
		}
		return err
	}, func(tx *Store) bool {
		ok, err := tx.StartThread(ctx, slackThread, "2")
		if err != nil {
			t.Error(err)
		}
		return ok
	})
	th, found, err := s.Thread(ctx, slackThread)
	if second || err != nil || !found || th.Task != "1" || th.Line == nil || th.Line.Origin.Account != "kai@example.com" {
		t.Errorf("second start took it: %v; thread %+v %v %v, want task 1 and the first line kept for the starter's name", second, th, found, err)
	}
}

func TestADeliveryStoredAsItCameIsListedWithItsBodyUntilItIsRead(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	for i, id := range []string{"Ev2", "Ev1"} {
		ev := domain.InboundEvent{Source: "slack", DeliveryID: id, Event: "events_api", ReceivedAt: at.Add(time.Duration(i) * time.Second), Outcome: domain.UnreadDelivery, Body: []byte(`{"envelope_id": "e-` + id + `"}`)}
		if first, err := s.RecordInbound(ctx, ev); err != nil || !first {
			t.Fatalf("record %s: %v %v", id, first, err)
		}
	}
	unread, err := s.UnreadInbound(ctx, "slack", 10)
	if err != nil || len(unread) != 2 || unread[0].DeliveryID != "Ev2" || string(unread[0].Body) != `{"envelope_id": "e-Ev2"}` {
		t.Fatalf("unread %+v %v, want both, oldest first, with their bodies", unread, err)
	}
	triedAndRead(t, s)
}

// triedAndRead counts two failed passes of Ev2, reads it, and checks it is no longer listed or counted.
func triedAndRead(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for want := 1; want <= 2; want++ {
		if n, err := s.TriedInbound(ctx, "slack", "Ev2"); err != nil || n != want {
			t.Fatalf("try %d counted %d %v", want, n, err)
		}
	}
	if err := s.FinishInbound(ctx, "slack", "Ev2", "passed to task 1"); err != nil {
		t.Fatal(err)
	}
	unread, _ := s.UnreadInbound(ctx, "slack", 10)
	if len(unread) != 1 || unread[0].DeliveryID != "Ev1" || unread[0].Tries != 0 {
		t.Errorf("unread %+v, want only Ev1 once Ev2 was read", unread)
	}
	if n, err := s.TriedInbound(ctx, "slack", "Ev2"); err != nil || n != 0 {
		t.Errorf("a try of a read delivery counted %d %v, want none", n, err)
	}
}

func TestWhyASurfaceLinkIsNotOpenIsKept(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	if _, found, err := s.SurfaceLink(ctx, "slack"); err != nil || found {
		t.Fatalf("before any: %v %v", found, err)
	}
	for _, reason := range []string{"there is no app-level token", ""} {
		if err := s.SetSurfaceLink(ctx, "slack", reason, time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		if got, found, err := s.SurfaceLink(ctx, "slack"); err != nil || !found || got != reason {
			t.Errorf("read %q %v %v, want %q", got, found, err, reason)
		}
	}
}

// A write of what is stored changes nothing.
func TestAWriteOfWhatTheLinkStateHoldsLeavesTheRowAlone(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	first := time.Unix(1, 0)
	for _, at := range []time.Time{first, time.Unix(2, 0)} {
		if err := s.SetSurfaceLink(ctx, "slack", "no token", at); err != nil {
			t.Fatal(err)
		}
	}
	var stamp time.Time
	if err := s.db.QueryRow(ctx, "SELECT updated_at FROM surface_links WHERE surface = 'slack'").Scan(&stamp); err != nil || !stamp.Equal(first) {
		t.Errorf("a write of what is stored moved the time to %v %v, want it left at %v", stamp, err, first)
	}
}

// A write of what is stored writes no row version and locks none: the row keeps its xmin and no xmax is set.
func TestAWriteOfWhatTheLinkStateHoldsWritesNothing(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	if err := s.SetSurfaceLink(ctx, "slack", "no token", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	version := func() (xmin, xmax string) {
		t.Helper()
		if err := s.db.QueryRow(ctx, "SELECT xmin::text, xmax::text FROM surface_links WHERE surface = 'slack'").Scan(&xmin, &xmax); err != nil {
			t.Fatal(err)
		}
		return xmin, xmax
	}
	xmin, _ := version()
	if err := s.SetSurfaceLink(ctx, "slack", "no token", time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	if gotMin, gotMax := version(); gotMin != xmin || gotMax != "0" {
		t.Errorf("a write of what is stored left xmin %s and xmax %s, want xmin %s and xmax 0", gotMin, gotMax, xmin)
	}
}

// A scope fault is its own row beside the link's reason, and goes when a scope it names is held.
func TestAScopeFaultIsItsOwnRowAndGoesWhenAScopeItNamesIsHeld(t *testing.T) {
	t.Parallel()
	s, ctx := freshStore(t), context.Background()
	for scopes, reason := range map[string]string{"groups:read": "no groups:read", "channels:read,groups:read": "no channel scope"} {
		if err := s.SetScopeFault(ctx, "slack", scopes, reason, time.Unix(2, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSurfaceLink(ctx, "slack", "no token", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if got, found, err := s.SurfaceLink(ctx, "slack"); err != nil || !found || got != "no token. no channel scope. no groups:read" {
		t.Errorf("read %q %v %v, want the three faults, the link's first", got, found, err)
	}
	if err := s.ClearHeldScopeFaults(ctx, "slack", []string{"channels:read", "chat:write"}); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.SurfaceLink(ctx, "slack"); err != nil || got != "no token. no groups:read" {
		t.Errorf("read %q %v, want only the fault of a scope still lacking and the link's", got, err)
	}
}
