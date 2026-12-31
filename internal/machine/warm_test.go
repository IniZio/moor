package machine

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// queueWarm is a warm service with a queue of builds for r1, which records how each ended.
type queueWarm struct {
	mu     sync.Mutex
	queue  []domain.WarmBuild
	ended  []string
	soon   int
	prep   domain.WarmRow
	forgot []string
}

func (q *queueWarm) Forget(_ context.Context, machine domain.RunnerID, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.forgot = append(q.forgot, string(machine)+" "+key)
	return nil
}

func (q *queueWarm) forgotten() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.forgot)
}

func (q *queueWarm) Preparation(context.Context, domain.Task) (domain.WarmRow, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.prep.Key == "" {
		return q.prep, domain.ErrNotFound
	}
	return q.prep, nil
}

func (q *queueWarm) Advance(ctx context.Context, t domain.Task, s domain.PrepareStep) (domain.WarmRow, error) {
	if _, err := q.Preparation(ctx, t); err != nil {
		return domain.WarmRow{}, err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prep, _ = q.prep.Prepared(s, time.Now())
	return q.prep, nil
}

func (q *queueWarm) Saves(context.Context, domain.RunnerID) ([]domain.TaskID, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.prep.Phase == domain.WarmSaving || q.prep.Phase == domain.WarmChecking {
		return []domain.TaskID{q.prep.Task}, nil
	}
	return nil, nil
}

func (q *queueWarm) Soon() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.soon++
}

func (*queueWarm) Pick(context.Context, domain.Repo, domain.Layout, domain.RunnerID, bool) domain.WarmPick {
	return domain.WarmPick{Cold: domain.ColdNone}
}

func (q *queueWarm) Next(context.Context, domain.RunnerID) (domain.WarmBuild, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 {
		return domain.WarmBuild{}, false, nil
	}
	return q.queue[0], true, nil
}

func (q *queueWarm) Done(_ context.Context, b domain.WarmBuild, got domain.WarmState, failure string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queue = q.queue[1:]
	q.ended = append(q.ended, b.Row.Key+" "+got.Image+failure)
	return nil
}

func (q *queueWarm) endings() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.ended...)
}

// warmLink answers each warm.build once release lets it, with the error fail gives the key, if any.
type warmLink struct {
	fakeLink
	release chan struct{}
	fail    map[string]error
	sent    chan wire.WarmBuild
}

func (l *warmLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	b, ok := body.(wire.WarmBuild)
	if !ok {
		return l.fakeLink.Open(ctx, op, body, out)
	}
	l.sent <- b
	<-l.release
	if err := l.fail[b.Key]; err != nil {
		return nil, err
	}
	out.(*wire.WarmBuildReply).State = wire.WarmState{Key: b.Key, Image: "img-" + b.Key, BuiltAt: time.Now()}
	return nopStream{}, nil
}

func warmHolding(t *testing.T, w Warm, l Link, proto int) *holding {
	t.Helper()
	c := NewControl(ControlConfig{
		Clock: nil, Warm: w, Log: slog.New(slog.DiscardHandler),
		Access: func(t domain.Task) wire.ProxyAccess {
			return wire.ProxyAccess{Portal: "https://portal.example", BoxToken: "box." + string(t.ID), DeskToken: "desk", TaskToken: "task"}
		},
		Images: wire.Images{Box: "registry.example.org/box:2"},
	})
	h := &holding{c: c, id: "r1", link: l, proto: proto, log: c.cfg.Log, starting: map[domain.TaskID]bool{}}
	t.Cleanup(h.wg.Wait)
	return h
}

func build(key string) domain.WarmBuild {
	return domain.WarmBuild{
		Row:   domain.WarmRow{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Machine: "r1", Key: key, Commit: "c1", Phase: domain.WarmBuilding},
		Setup: "make setup", Patches: []domain.Patch{{Name: "a.patch", Diff: "d"}},
	}
}

func TestAMachineRunsOneWarmBuildAtATimeAndEachEndsReadyOrFailed(t *testing.T) {
	q := &queueWarm{queue: []domain.WarmBuild{build("k1"), build("k2")}}
	l := &warmLink{release: make(chan struct{}), sent: make(chan wire.WarmBuild, 4), fail: map[string]error{"k2": &wire.Error{Code: wire.CodeInternal, Msg: "set up with make setup: exit 2"}}}
	h := warmHolding(t, q, l, wire.ProtoWarm)
	ctx := context.Background()
	if err := h.warmBuild(ctx); err != nil {
		t.Fatal(err)
	}
	first := <-l.sent
	if err := h.warmBuild(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-l.sent:
		t.Fatalf("a second build %s was sent while %s ran", b.Key, first.Key)
	case <-time.After(50 * time.Millisecond):
	}
	if first.Task != string(build("k1").Row.Build()) || first.Proxies.BoxToken != "box."+first.Task || first.Proxies.DeskToken != "" || first.Proxies.TaskToken != "" {
		t.Errorf("the build's proxies: task %s, %+v", first.Task, first.Proxies)
	}
	if first.Setup != "make setup" || len(first.Patches) != 1 || first.Commit != "c1" || first.Images == nil || first.Images.Box != "registry.example.org/box:2" || first.BudgetSeconds <= 0 {
		t.Errorf("the build = %+v", first)
	}
	l.release <- struct{}{}
	h.wg.Wait()
	if err := h.warmBuild(ctx); err != nil {
		t.Fatal(err)
	}
	<-l.sent
	l.release <- struct{}{}
	h.wg.Wait()
	got := q.endings()
	if len(got) != 2 || got[0] != "k1 img-k1" || got[1] != "k2 set up with make setup: exit 2" {
		t.Errorf("endings %v", got)
	}
}

func TestARunnerErrorWithNoMessageEndsTheBuildFailed(t *testing.T) {
	for _, msg := range []string{"", "\nmake: *** [setup] Error 2", " \t\nlog"} {
		q := &queueWarm{queue: []domain.WarmBuild{build("k1")}}
		l := &warmLink{release: make(chan struct{}, 1), sent: make(chan wire.WarmBuild, 1), fail: map[string]error{"k1": &wire.Error{Code: wire.CodeInternal, Msg: msg}}}
		l.release <- struct{}{}
		h := warmHolding(t, q, l, wire.ProtoWarm)
		if err := h.warmBuild(context.Background()); err != nil {
			t.Fatal(err)
		}
		<-l.sent
		h.wg.Wait()
		if got := q.endings(); len(got) != 1 || got[0] != "k1 the host reported an error with no message" {
			t.Errorf("message %q: endings %q", msg, got)
		}
	}
}

func TestABuildCutShortByTheLinkStaysForTheNextLink(t *testing.T) {
	q := &queueWarm{queue: []domain.WarmBuild{build("k1")}}
	l := &warmLink{release: make(chan struct{}, 1), sent: make(chan wire.WarmBuild, 1), fail: map[string]error{"k1": context.Canceled}}
	l.release <- struct{}{}
	h := warmHolding(t, q, l, wire.ProtoWarm)
	if err := h.warmBuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-l.sent
	h.wg.Wait()
	if got := q.endings(); len(got) != 0 {
		t.Errorf("a cut build was recorded as %v", got)
	}
}

func TestARunnerBeforeWarmStatesIsSentNoBuild(t *testing.T) {
	q := &queueWarm{queue: []domain.WarmBuild{build("k1")}}
	l := &warmLink{release: make(chan struct{}), sent: make(chan wire.WarmBuild, 1)}
	h := warmHolding(t, q, l, wire.ProtoImages)
	if err := h.warmBuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.wg.Wait()
	if len(l.sent) != 0 {
		t.Error("a runner at protocol 2 was sent a warm build")
	}
}
