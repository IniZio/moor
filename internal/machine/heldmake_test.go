package machine

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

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

func (k *keepRig) boxRow(key domain.TaskID) (domain.Box, error) {
	return k.mem.BoxByKey(context.Background(), key) //nolint:wrapcheck // a test double
}

func TestAMadeBoxIsCreatingOnAHostWithRoomThenRunsOnceItsHostMakesIt(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoHeldBox)
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil || b.State != domain.HeldBoxCreating || b.Host != "r1" || b.Name != "api" || b.Owner != "kai" {
		t.Fatalf("made %+v, %v, want kai's api creating on r1", b, err)
	}
	k.reconcile()
	if len(l.makes) != 1 || l.makes[0].Fence != (wire.Fence{Task: string(b.Key), Run: 1, Gen: 1}) {
		t.Fatalf("the host was sent %+v, want one box.make of %s", l.makes, b.Key)
	}
	if got, err := k.boxRow(b.Key); err != nil || got.State != domain.HeldBoxRunning {
		t.Fatalf("after the make the row is %+v, %v, want running", got, err)
	}
	k.reconcile()
	if len(l.makes) != 1 {
		t.Errorf("a running Box was made again: %d box.make", len(l.makes))
	}
}

func TestABoxMadeForARepositoryKeepsItOnItsRow(t *testing.T) {
	k, _ := makeRig(t, 1, wire.ProtoBoxRepo)
	shop := domain.Repo{Host: "github.com", Path: "acme/shop"}
	b, err := k.h.c.MakeBoxFor(context.Background(), "kai", "shop", time.Hour, shop, "")
	if err != nil || b.Repo != shop {
		t.Fatalf("made %+v, %v, want it made for %s", b, err, shop)
	}
	if got, err := k.boxRow(b.Key); err != nil || got.Repo != shop {
		t.Fatalf("the row is %+v, %v, want it made for %s", got, err, shop)
	}
}

func TestTheMakeOfABoxForARepositorySendsItAndTheSetupLineATaskOnItRuns(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoBoxRepo)
	shop := domain.Repo{Host: "github.com", Path: "acme/shop"}
	k.h.c.cfg.Setup = func(_ context.Context, t domain.Task) (string, error) {
		if t.Repo != shop || t.StartedBy != "kai" || t.Lock == nil {
			return "", nil
		}
		return "make setup", nil
	}
	b, err := k.h.c.MakeBoxFor(context.Background(), "kai", "shop", time.Hour, shop, "")
	if err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	want := wire.Repo{Host: "github.com", Path: "acme/shop"}
	if len(l.makes) != 1 || l.makes[0].Repo != want || len(l.makes[0].Repos) != 1 || l.makes[0].Repos[0].Repo != want || l.makes[0].Setup != "make setup" {
		t.Fatalf("the host was sent %+v, want one box.make of %s with its setup line", l.makes, shop)
	}
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxRunning {
		t.Errorf("after the make the row is %+v, want running", got)
	}
}

func TestTheMakeOfABoxForARepositoryCarriesItsOwnersGitIdentityAndOfOneForNoneNoIdentity(t *testing.T) {
	k, l := makeRig(t, 2, wire.ProtoBoxRepo)
	k.h.c.cfg.Logins = func(context.Context, []domain.Person) (map[domain.Person]string, error) {
		return map[domain.Person]string{"github.com/1234567": "kai-w"}, nil
	}
	shop := domain.Repo{Host: "github.com", Path: "acme/shop"}
	if _, err := k.h.c.MakeBoxFor(context.Background(), "github.com/1234567", "shop", time.Hour, shop, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := k.h.c.MakeBox(context.Background(), "github.com/1234567", "bare"); err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	want := &wire.GitIdentity{Name: "kai-w", Email: "1234567+kai-w@users.noreply.github.com"}
	var withRepo, bare int
	for _, m := range l.makes {
		switch {
		case m.Repo != (wire.Repo{}) && reflect.DeepEqual(m.Git, want):
			withRepo++
		case m.Repo == (wire.Repo{}) && m.Git == nil:
			bare++
		}
	}
	if len(l.makes) != 2 || withRepo != 1 || bare != 1 {
		t.Fatalf("the host was sent %+v, want the Box for a repository with %+v and the one for none with no identity", l.makes, *want)
	}
}

func TestABoxWhoseSetupFailedFailsWithTheLinesLastLines(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoBoxRepo)
	l.err = &wire.Error{Code: wire.CodeRefused, Msg: "The setup line failed: make setup\nE: no package left-pad"}
	b, err := k.h.c.MakeBoxFor(context.Background(), "kai", "shop", time.Hour, domain.Repo{Host: "github.com", Path: "acme/shop"}, "")
	if err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxFailed || got.Reason != l.err.Msg {
		t.Fatalf("the row is %+v, want failed with %q", got, l.err.Msg)
	}
	k.reconcile()
	if len(l.makes) != 1 {
		t.Errorf("a failed Box was made again: %d box.make", len(l.makes))
	}
}

func TestNoHostOfAnOlderRunnerMakesABoxForARepository(t *testing.T) {
	k, _ := makeRig(t, 1, wire.ProtoClaim)
	_, err := k.h.c.MakeBoxFor(context.Background(), "kai", "shop", time.Hour, domain.Repo{Host: "github.com", Path: "acme/shop"}, "")
	var refusal domain.BoxRefusal
	if !errors.As(err, &refusal) || !strings.Contains(string(refusal), "runner is updating or too old") {
		t.Fatalf("made with %v, want the old runner's refusal", err)
	}
}

func TestABoxTheHostCannotMakeFailsWithTheHostsReason(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoHeldBox)
	l.err = &wire.Error{Code: wire.CodeInternal, Msg: "runner: make Box box-1: docker: no box image\nmore detail"}
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	got, err := k.boxRow(b.Key)
	if err != nil || got.State != domain.HeldBoxFailed || got.Reason != "runner: make Box box-1: docker: no box image" {
		t.Fatalf("the row is %+v, %v, want failed with the host's first line", got, err)
	}
}

func TestABoxTheClusterHasNoRoomForWaitsAndSaysSo(t *testing.T) {
	k, l := makeRig(t, 1, wire.ProtoHeldBox)
	l.err = &wire.Error{Code: wire.CodeBusy, Msg: "no node has room: 5 Insufficient memory."}
	b, err := k.h.c.MakeBox(context.Background(), "kai", "api")
	if err != nil {
		t.Fatal(err)
	}
	k.reconcile()
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxCreating || got.Reason != l.err.Msg {
		t.Fatalf("the row is %+v, want creating with %q", got, l.err.Msg)
	}
	l.err = nil
	k.reconcile()
	if got, _ := k.boxRow(b.Key); got.State != domain.HeldBoxRunning || got.Reason != "" {
		t.Fatalf("the row is %+v, want running with no reason", got)
	}
}

func TestNoBoxIsMadeWhenNoHostHasAFreeSlotOrSpeaksBoxMake(t *testing.T) {
	for _, c := range []struct {
		name        string
		free, proto int
		want        string
	}{
		{"no free slot", 0, wire.ProtoHeldBox, "No host has a free slot for Box api. engine-03's 2 slots are held by"},
		{"an old runner", 1, wire.ProtoBoxSSH, "No host can make Box api yet. engine-03's runner is updating or too old"},
	} {
		k, l := makeRig(t, c.free, c.proto)
		_, err := k.h.c.MakeBox(context.Background(), "kai", "api")
		var refused domain.BoxRefusal
		if !errors.As(err, &refused) || !strings.Contains(string(refused), c.want) {
			t.Errorf("%s: made with %v, want refused with %q", c.name, err, c.want)
		}
		k.reconcile()
		if all, _ := k.mem.AllBoxes(context.Background()); len(all) != 0 || len(l.makes) != 0 {
			t.Errorf("%s: %d rows and %d box.make, want none", c.name, len(all), len(l.makes))
		}
	}
}

func TestABoxRefusalIsOneSentenceAboutAHostForAPersonNotATask(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	linked := func(id, name string, r domain.Room) domain.Machine {
		return domain.Machine{ID: domain.RunnerID(id), Name: name, PubKey: []byte{1}, Holder: "p1", HeardAt: now, Room: &r}
	}
	full := func(slots int, holders []domain.TaskID, boxes []domain.BoxHolder) domain.Room {
		return domain.Room{Slots: slots, Taken: len(holders) + len(boxes), Holders: holders, Boxes: boxes, Proto: wire.ProtoHeldBox}
	}
	mia := []domain.BoxHolder{{Key: "box-1", Name: "api", Owner: "Mia"}}
	for _, c := range []struct {
		name string
		ms   []domain.Machine
		want string
	}{
		{"no host is linked", nil, "No host is linked to make Box web on. The Box can be made once a host has linked."},
		{
			"a full host",
			[]domain.Machine{linked("r1", "build-queue", full(3, []domain.TaskID{"7", "8"}, mia))},
			"No host has a free slot for Box web. build-queue's 3 slots are held by 2 running tasks and Box api of Mia.",
		},
		{
			"a host held by Boxes alone",
			[]domain.Machine{linked("r1", "build-queue", full(1, nil, mia))},
			"No host has a free slot for Box web. build-queue's 1 slot is held by Box api of Mia.",
		},
		{"several full hosts name the one with most slots", []domain.Machine{
			linked("r1", "small", full(2, []domain.TaskID{"7", "8"}, nil)),
			linked("r2", "big", full(5, []domain.TaskID{"1", "2", "3", "4", "5"}, nil)),
			linked("r3", "mid", full(3, []domain.TaskID{"9", "10", "11"}, nil)),
		}, "No host has a free slot for Box web. big's 5 slots are held by 5 running tasks."},
		{
			"a runner too old",
			[]domain.Machine{linked("r1", "engine-03", domain.Room{Slots: 2, Free: 1, Proto: wire.ProtoBoxSSH})},
			"No host can make Box web yet. engine-03's runner is updating or too old, and the Box can be made once it has updated.",
		},
	} {
		host, why := hostForBox("web", c.ms, nil, now, false)
		if host != "" || why != c.want {
			t.Errorf("%s: host %q, refusal %q, want %q", c.name, host, why, c.want)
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
	k.reconcile()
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
	k.reconcile()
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
	k.reconcile()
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

func TestABoxWhoseStartNeedsAWarmStateSkipsAHostThatCannotSaveThem(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	host := func(id string, can *domain.HostFacts) domain.Machine {
		return domain.Machine{
			ID: domain.RunnerID(id), Name: id, PubKey: []byte{1}, Holder: "p1", HeardAt: now, Can: can,
			Room: &domain.Room{Slots: 4, Free: 4, Proto: wire.ProtoHeldBox},
		}
	}
	docker := host("docker", &domain.HostFacts{SleepKeeps: true, Warm: true})
	kube := host("kube", &domain.HostFacts{Provider: domain.ProviderKube})
	old := host("old", nil)
	for _, c := range []struct {
		name     string
		ms       []domain.Machine
		needWarm bool
		want     domain.RunnerID
	}{
		{"a kube host takes a Box that needs no warm state", []domain.Machine{kube}, false, "kube"},
		{"a kube host is skipped for one that does", []domain.Machine{kube, docker}, true, "docker"},
		{"no host that can warm leaves none", []domain.Machine{kube}, true, ""},
		{"a host that reported nothing places as before", []domain.Machine{old}, true, "old"},
	} {
		got, _ := hostForBoxStart("web", c.ms, nil, now, false, c.needWarm)
		if got != c.want {
			t.Errorf("%s: host %q, want %q", c.name, got, c.want)
		}
	}
}
