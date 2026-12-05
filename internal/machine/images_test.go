package machine

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

var operatorImages = wire.Images{Box: "registry.example.org/box:7", Desk: "registry.example.org/desk:7", Relay: "registry.example.org/relay:7", Proxy: "registry.example.org/proxy:7"}

func startOn(t *testing.T, proto int, lock ...domain.Lock) wire.TaskStart {
	t.Helper()
	if len(lock) == 1 {
		return startLocked(t, proto, func(context.Context, domain.Task, domain.Lock) (*domain.Lock, error) { return &lock[0], nil })
	}
	return startLocked(t, proto, nil)
}

func startLocked(t *testing.T, proto int, lock func(context.Context, domain.Task, domain.Lock) (*domain.Lock, error)) wire.TaskStart {
	t.Helper()
	k := newKeepRig(t)
	k.h.c.cfg.Lock = lock
	k.h.c.cfg.Access = func(domain.Task) wire.ProxyAccess { return wire.ProxyAccess{} }
	k.h.c.cfg.Images = operatorImages
	k.h.proto = proto
	ctx := context.Background()
	if _, err := k.svc.StartByPerson(ctx, task.StartInput{ID: "t1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	out, err := k.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	k.h.start(ctx, out.Task)
	if len(k.link.starts) != 1 {
		t.Fatalf("%d starts sent, want 1", len(k.link.starts))
	}
	return k.link.starts[0]
}

func TestAStartNamesTheOperatorsImagesToARunnerThatReadsThem(t *testing.T) {
	if got := startOn(t, wire.ProtoImages).Images; got == nil || *got != operatorImages {
		t.Fatalf("the start named %+v, want %+v", got, operatorImages)
	}
}

func TestAStartOfATaskLockedToOlderImagesNamesTheLockedOnesNotTheOperatorsNewer(t *testing.T) {
	old := domain.LockImages{Box: "registry.example.org/box:6", Desk: "registry.example.org/desk:6"}
	got := startOn(t, wire.ProtoImages, domain.Lock{Images: old}).Images
	if got == nil || *got != (wire.Images{Box: old.Box, Desk: old.Desk}) {
		t.Fatalf("the start named %+v, want the locked %+v", got, old)
	}
}

// imagesLink records the images the portal names to the runner for pulling, and the order of the ops sent.
type imagesLink struct {
	fakeLink
	refusal error
	named   []wire.Images
	kept    [][]string
	box     string
}

func (l *imagesLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if offer, ok := body.(wire.ImagesOffer); ok {
		l.named, l.kept = append(l.named, offer.Images), append(l.kept, offer.Keep)
		if l.refusal != nil {
			return nil, l.refusal
		}
		if r, ok := out.(*wire.ImagesReply); ok {
			r.Box = l.box
		}
	}
	return l.fakeLink.Open(ctx, op, body, out)
}

func TestTheBoxImageContentARunnerGivesIsRecordedAndAChangeHasTheWarmServiceSweep(t *testing.T) {
	store, w := &noteStore{}, &queueWarm{}
	l := &imagesLink{box: "sha256:c1"}
	c := NewControl(ControlConfig{Store: store, Images: operatorImages, Warm: w, Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, log: c.cfg.Log}
	for range 2 {
		h.offerImages(context.Background())
	}
	if store.box != [2]string{operatorImages.Box, "sha256:c1"} || w.soon != 1 {
		t.Fatalf("the row names %q and the warm service swept %d times, want the content once", store.box, w.soon)
	}
	l.box = "sha256:c2"
	h.offerImages(context.Background())
	if store.box[1] != "sha256:c2" || w.soon != 2 {
		t.Fatalf("new content: the row names %q and the warm service swept %d times", store.box, w.soon)
	}
}

// protoLink is a runner of a protocol that answers its status, and ends the link once the portal stops holding it.
type protoLink struct {
	imagesLink
	proto int
}

func (l *protoLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if r, ok := out.(*wire.RunnerStatusReply); ok {
		r.Proto = l.proto
	}
	return l.imagesLink.Open(ctx, op, body, out)
}

// lostStore is a machine row whose link a newer one took at the first tick.
type lostStore struct{ noteStore }

func (*lostStore) Heard(context.Context, domain.RunnerID, int64, time.Time) (bool, error) {
	return false, nil
}

func TestARunnersLayoutIsRecordedAtLinkWithNoImageOfferAndAChangeHasTheWarmServiceSweep(t *testing.T) {
	store, w := &lostStore{}, &queueWarm{}
	c := NewControl(ControlConfig{Store: store, Warm: w, Clock: tasktest.NewClock(offeredAt), Tick: time.Hour, Log: slog.New(slog.DiscardHandler)})
	for i, step := range []struct {
		proto int
		want  domain.MachineLayout
		soon  int
	}{{wire.ProtoBoxExec, domain.MachineLayoutRoot, 1}, {wire.ProtoPrefetch, domain.MachineLayoutPerRepo, 2}, {wire.ProtoPrefetch, domain.MachineLayoutPerRepo, 2}} {
		if err := c.Serve(t.Context(), Peer{ID: "r1", Gen: int64(i + 1)}, &protoLink{proto: step.proto}); err != nil {
			t.Fatal(err)
		}
		if store.layout != step.want || w.soon != step.soon {
			t.Fatalf("after a link at protocol %d the row says %q and the warm service swept %d times, want %q and %d", step.proto, store.layout, w.soon, step.want, step.soon)
		}
	}
}

func offerAll(t *testing.T, images wire.Images, r Releases, l Link) {
	t.Helper()
	c := NewControl(ControlConfig{Store: &noteStore{}, Releases: r, Images: images, Clock: tasktest.NewClock(offeredAt), Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, log: c.cfg.Log}
	h.offerOnLink(context.Background(), Peer{ID: "r1", Build: "b1", OS: "linux", Arch: "amd64"})
}

func TestARunnerIsToldTheOperatorsImagesOnceItLinksAfterItsUpdate(t *testing.T) {
	l := &imagesLink{}
	offerAll(t, operatorImages, fixedRelease{u: b2, ok: true}, l)
	if len(l.named) != 1 || l.named[0] != operatorImages {
		t.Fatalf("the runner was told %+v, want %+v once", l.named, operatorImages)
	}
	if got := l.ops; len(got) != 2 || got[0] != wire.KindUpdate || got[1] != wire.KindImages {
		t.Fatalf("ops %v, want the update first, since a runner that takes it restarts and is told on its next link", got)
	}
}

func TestAnImagesOfferAsksTheRunnerToKeepTheImagesLiveTasksLocksName(t *testing.T) {
	locked := []string{"registry.example.org/box:6", "registry.example.org/desk:6"}
	l := &imagesLink{}
	c := NewControl(ControlConfig{
		Store: &noteStore{}, Images: operatorImages, Log: slog.New(slog.DiscardHandler),
		Locked: func(context.Context) ([]string, error) { return locked, nil },
	})
	(&holding{c: c, id: "r1", link: l, log: c.cfg.Log}).offerImages(context.Background())
	if len(l.kept) != 1 || !slices.Equal(l.kept[0], locked) {
		t.Fatalf("the offer kept %q, want the locked %q", l.kept, locked)
	}
}

func TestARunnerIsToldNoImagesWhenTheOperatorNamesNone(t *testing.T) {
	l := &imagesLink{}
	offerAll(t, wire.Images{}, nil, l)
	if len(l.ops) != 0 {
		t.Fatalf("ops %v, want none", l.ops)
	}
}

func TestARunnerThatDoesNotKnowTheImagesOpIsNotAFailure(t *testing.T) {
	l := &imagesLink{refusal: &wire.Error{Code: wire.CodeUnknownOp, Msg: "images"}}
	offerAll(t, operatorImages, nil, l)
	if len(l.named) != 1 {
		t.Fatalf("the portal told %d times, want one try that an older runner answers with unknown_op", len(l.named))
	}
}

func TestAStartToARunnerOfTheOlderProtocolCarriesNoImages(t *testing.T) {
	if got := startOn(t, wire.MinProto).Images; got != nil {
		t.Fatalf("an older runner refuses a field it does not know, so the start must not carry %+v", got)
	}
}
