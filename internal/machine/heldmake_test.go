package machine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// roomed is a store whose one machine, r1, is linked with room.
type roomed struct {
	Store
	m domain.Machine
}

func (s roomed) Machines(context.Context) ([]domain.Machine, error) {
	return []domain.Machine{s.m}, nil
}

// makeLink answers box.make with err when set, and passes every other op to the fake runner.
type makeLink struct {
	*fakeLink
	err   *wire.Error
	makes []wire.BoxMake
}

func (l *makeLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if m, ok := body.(wire.BoxMake); ok && op == wire.KindBoxMake {
		l.mu.Lock()
		l.makes = append(l.makes, m)
		l.mu.Unlock()
		if l.err != nil {
			return nil, l.err
		}
	}
	return l.fakeLink.Open(ctx, op, body, out)
}

// makeRig is r1 linked with free slots of its room, its runner of proto.
func makeRig(t *testing.T, free, proto int) (*keepRig, *makeLink) {
	t.Helper()
	k := holdRig(t, 2)
	k.h.c.cfg.Boxes = k.mem
	l := &makeLink{fakeLink: k.link}
	k.h.link, k.h.proto = l, proto
	slots := max(free, 2)
	room := &domain.Room{Slots: slots, Free: free, Taken: slots - free, Proto: proto}
	k.h.c.cfg.Store = roomed{Store: k.h.c.cfg.Store, m: domain.Machine{ID: "r1", Name: "engine-03", PubKey: []byte{1}, Holder: "p1", HeardAt: k.clock.Now(), Room: room}}
	return k, l
}

func (k *keepRig) settle() {
	k.t.Helper()
	k.reconcile()
	k.h.wg.Wait()
}

func (k *keepRig) boxRow(key domain.TaskID) (domain.Box, error) {
	return k.mem.BoxByKey(context.Background(), key) //nolint:wrapcheck // a test double
}

func TestAMadeBoxIsCreatingOnAHostWithRoomThenRunsOnceItsHostMakesIt(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoHeldBox)
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil || b.State != domain.HeldBoxCreating || b.Host != "r1" || b.Name != "api" || b.Owner != "kai" {
		t.Fatalf("made %+v, %v, want kai's api creating on r1", b, err)
	}
	k.settle()
	if len(l.makes) != 1 || l.makes[0].Fence != (wire.Fence{Task: string(b.Key), Run: 1, Gen: 1}) {
		t.Fatalf("the host was sent %+v, want one box.make of %s", l.makes, b.Key)
	}
	if got, err := k.boxRow(b.Key); err != nil || got.State != domain.HeldBoxRunning {
		t.Fatalf("after the make the row is %+v, %v, want running", got, err)
	}
	k.settle()
	if len(l.makes) != 1 {
		t.Errorf("a running Box was made again: %d box.make", len(l.makes))
	}
}

func TestABoxTheHostCannotMakeFailsWithTheHostsReason(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoHeldBox)
	l.err = &wire.Error{Code: wire.CodeInternal, Msg: "runner: make Box box-1: docker: no box image\nmore detail"}
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil {
		t.Fatal(err)
	}
	k.settle()
	got, err := k.boxRow(b.Key)
	if err != nil || got.State != domain.HeldBoxFailed || got.Reason != "runner: make Box box-1: docker: no box image" {
		t.Fatalf("the row is %+v, %v, want failed with the host's first line", got, err)
	}
}

func TestNoBoxIsMadeWhenNoHostHasAFreeSlotOrSpeaksBoxMake(t *testing.T) {
	for _, c := range []struct {
		name        string
		free, proto int
		want        string
	}{
		{"no free slot", 0, wire.ProtoHeldBox, "this host has no free slot for Box api: its 2 slots are held by"},
		{"an old runner", 1, wire.ProtoBoxSSH, "its runner speaks protocol 24, before 25, which carries it"},
	} {
		k, l := makeRig(t, c.free, c.proto)
		_, err := k.h.c.MakeBox(context.Background(), "kai", "api")
		var refused domain.BoxRefusal
		if !errors.As(err, &refused) || !strings.Contains(string(refused), c.want) {
			t.Errorf("%s: made with %v, want refused with %q", c.name, err, c.want)
		}
		k.settle()
		if all, _ := k.mem.AllBoxes(context.Background()); len(all) != 0 || len(l.makes) != 0 {
			t.Errorf("%s: %d rows and %d box.make, want none", c.name, len(all), len(l.makes))
		}
	}
}

func TestANameIsOncePerPersonAndMoorPicksAFreeOneWhenNoneIsGiven(t *testing.T) {
	k, _ := makeRig(t, 4, wire.ProtoHeldBox)
	ctx := context.Background()
	if _, err := k.h.c.MakeBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.h.c.MakeBox(ctx, "kai", "api"); !errors.Is(err, domain.ErrExists) {
		t.Errorf("kai's second api: %v, want it exists", err)
	}
	if _, err := k.h.c.MakeBox(ctx, "ann", "api"); err != nil {
		t.Errorf("ann's api beside kai's: %v", err)
	}
	var names []domain.BoxName
	for range 2 {
		b, err := k.h.c.MakeBox(ctx, "kai", "")
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, b.Name)
	}
	if names[0] != "box" || names[1] != "box-2" {
		t.Errorf("moor named kai's Boxes %v, want box then box-2", names)
	}
}

// madeBox is kai's Box api, made and listed by the runner.
func (k *keepRig) madeBox() domain.Box {
	k.t.Helper()
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil {
		k.t.Fatal(err)
	}
	k.settle()
	k.link.held = append(k.link.held, string(b.Key))
	return b
}

func TestOnlyTheOwnerDeletesABox(t *testing.T) {
	k, _ := makeRig(t, 1, wire.ProtoHeldBox)
	ctx := context.Background()
	k.madeBox()
	if err := k.h.c.DeleteBox(ctx, "ann", "1"); !errors.Is(err, domain.ErrNotBoxOwner) {
		t.Fatalf("ann deleting kai's Box: %v, want only its owner", err)
	}
	if err := k.h.c.DeleteBox(ctx, "ann", "api"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ann deleting api, a name she holds none of: %v, want not found", err)
	}
	if err := k.h.c.DeleteBox(ctx, "kai", "99"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleting a Box no one holds: %v, want not found", err)
	}
}

func TestABoxDeletedWhileItsHostIsAwayFreesItsNameAtOnce(t *testing.T) {
	k, _ := makeRig(t, 2, wire.ProtoHeldBox)
	ctx := context.Background()
	old := k.madeBox()
	if err := k.h.c.DeleteBox(ctx, "kai", "api"); err != nil {
		t.Fatal(err)
	}
	again, err := k.h.c.MakeBox(ctx, "kai", "api")
	if err != nil {
		t.Fatalf("making api again while the deleted one waits for its host: %v", err)
	}
	k.settle()
	if n := k.link.count(wire.KindTaskStop); n != 1 {
		t.Fatalf("the host's pass sent %d task.stop, want one for the deleted Box", n)
	}
	if _, err := k.boxRow(old.Key); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the deleted Box's row reads %v, want it gone", err)
	}
	if got, err := k.boxRow(again.Key); err != nil || got.State != domain.HeldBoxRunning {
		t.Errorf("the new api reads %+v, %v, want it running", got, err)
	}
}

func TestADeletedBoxIsRemovedWhenItsHostLinksAgain(t *testing.T) {
	k, _ := makeRig(t, 1, wire.ProtoHeldBox)
	ctx := context.Background()
	b := k.madeBox()
	for range 2 {
		if err := k.h.c.DeleteBox(ctx, "kai", "api"); err != nil {
			t.Fatalf("kai deleting api while its host is away: %v", err)
		}
	}
	if got, err := k.boxRow(b.Key); err != nil || got.State != domain.HeldBoxDeleted || k.link.count(wire.KindTaskStop) != 0 {
		t.Fatalf("before the host's next pass the row is %+v, %v, with %d task.stop", got, err, k.link.count(wire.KindTaskStop))
	}
	k.settle()
	if n := k.link.count(wire.KindTaskStop); n != 1 {
		t.Fatalf("the host's pass sent %d task.stop, want one", n)
	}
	if _, err := k.boxRow(b.Key); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("after the stop the row reads %v, want it gone", err)
	}
	if err := k.h.c.DeleteBox(ctx, "kai", "api"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleting it once more: %v, want not found", err)
	}
}
