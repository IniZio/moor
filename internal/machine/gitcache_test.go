package machine

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// gitTidy lists the machine's mirrors and asks it to remove the ones named in remove, recording what it learned.
type gitTidy struct {
	mu     sync.Mutex
	remove []domain.Repo
	rows   []domain.MirrorRow
	busy   [][]domain.Repo
	errs   []error
	calls  int
}

func (g *gitTidy) Tidy(ctx context.Context, _ domain.RunnerID,
	list func(context.Context) ([]domain.MirrorRow, []domain.Repo, error),
	remove func(context.Context, []domain.Repo) ([]domain.Repo, error),
) error {
	rows, mounted, err := list(ctx)
	var busy []domain.Repo
	if err == nil && len(g.remove) > 0 {
		busy, err = remove(ctx, g.remove)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.rows, g.busy, g.errs = rows, append(g.busy, mounted, busy), append(g.errs, err)
	return err
}

func (g *gitTidy) seen() (int, []domain.MirrorRow, [][]domain.Repo, []error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls, g.rows, g.busy, g.errs
}

// gitCacheLink answers gitcache.list and gitcache.remove, or fails each with refusal, and records the ops.
type gitCacheLink struct {
	fakeLink
	list    wire.GitCacheListReply
	busy    []wire.Repo
	refusal error
	asked   []wire.Kind
	removed []wire.GitCacheRemove
}

func (l *gitCacheLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindGitCacheList && op != wire.KindGitCacheRemove {
		return l.fakeLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, op)
	if l.refusal != nil {
		return nil, l.refusal
	}
	if op == wire.KindGitCacheList {
		*out.(*wire.GitCacheListReply) = l.list
	} else {
		l.removed = append(l.removed, body.(wire.GitCacheRemove))
		*out.(*wire.GitCacheRemoveReply) = wire.GitCacheRemoveReply{Busy: l.busy}
	}
	return nopStream{}, nil
}

func (l *gitCacheLink) ops() []wire.Kind {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.asked)
}

func gitHolding(t *testing.T, g GitCache, l Link) (*holding, *tasktest.Clock) {
	t.Helper()
	clock := tasktest.NewClock(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	c := NewControl(ControlConfig{Clock: clock, GitCache: g, Log: slog.New(slog.DiscardHandler)})
	h := &holding{c: c, id: "r1", link: l, proto: wire.Proto, log: c.cfg.Log, starting: map[domain.TaskID]bool{}}
	t.Cleanup(h.wg.Wait)
	return h, clock
}

var gitShop = wire.Repo{Host: "github.com", Path: "example-org/shop-web"}

func TestTheGitCacheTidyReadsTheRunnersMirrorsAndRemovesThroughTheLink(t *testing.T) {
	filled := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	docs := wire.Repo{Host: "github.com", Path: "example-org/docs"}
	l := &gitCacheLink{
		list: wire.GitCacheListReply{Mirrors: []wire.GitMirror{
			{Repo: gitShop, Branch: "main", Tip: "8d1e04f", SizeBytes: 84_000_000, Packs: 3, FilledAt: filled, RefreshedAt: filled.Add(time.Hour), FirstFillSeconds: 802},
			{Repo: docs, Busy: true, Failure: "no complete fill"},
		}},
		busy: []wire.Repo{docs},
	}
	g := &gitTidy{remove: []domain.Repo{domainRepo(gitShop), domainRepo(docs)}}
	h, _ := gitHolding(t, g, l)
	h.tidyGitCache(context.Background())
	h.wg.Wait()
	_, rows, busy, errs := g.seen()
	wantShop := domain.MirrorRow{
		Repo: domainRepo(gitShop), Branch: "main", Tip: "8d1e04f", SizeBytes: 84_000_000, Packs: 3, FilledAt: filled,
		RefreshedAt: filled.Add(time.Hour), UsedAt: filled.Add(time.Hour), FirstFillSeconds: 802,
	}
	if len(rows) != 2 || rows[0] != wantShop || rows[1].Failure != "no complete fill" {
		t.Errorf("the service read %+v, want shop with its last refresh as its last use, and docs with its failure", rows)
	}
	if !slices.Equal(busy[0], []domain.Repo{domainRepo(docs)}) || !slices.Equal(busy[1], []domain.Repo{domainRepo(docs)}) || errs[0] != nil {
		t.Errorf("the service learned busy %v and %v, want docs at the list and at the removal", busy, errs)
	}
	if len(l.removed) != 1 || !slices.Equal(l.removed[0].Repos, []wire.Repo{gitShop, docs}) {
		t.Errorf("the runner was asked to remove %+v", l.removed)
	}
}

func TestTheGitCacheIsTidiedOnTheFirstTickThenAtMostEveryFiveMinutes(t *testing.T) {
	g := &gitTidy{}
	h, clock := gitHolding(t, g, &gitCacheLink{})
	for _, advance := range []time.Duration{0, 2 * time.Second, 4 * time.Minute, time.Minute, 2 * time.Second} {
		clock.Advance(advance)
		h.tidyGitCache(context.Background())
		h.wg.Wait()
	}
	if calls, _, _, _ := g.seen(); calls != 2 {
		t.Errorf("tidied %d times, want on the first tick and five minutes later", calls)
	}
}

func TestARunnerThatDoesNotKnowTheGitCacheOpsIsAskedNoMoreOnThatLink(t *testing.T) {
	l := &gitCacheLink{refusal: &wire.Error{Code: wire.CodeUnknownOp, Msg: string(wire.KindGitCacheList)}}
	g := &gitTidy{}
	h, clock := gitHolding(t, g, l)
	for range 3 {
		h.tidyGitCache(context.Background())
		h.wg.Wait()
		clock.Advance(gitCacheEvery)
	}
	if got := l.ops(); !slices.Equal(got, []wire.Kind{wire.KindGitCacheList}) {
		t.Errorf("the runner was asked %v, want one list", got)
	}
	if _, _, _, errs := g.seen(); len(errs) != 1 || !errors.Is(errs[0], &wire.Error{Code: wire.CodeUnknownOp}) {
		t.Errorf("the service learned %v, want the refusal, so it changes no row", errs)
	}
	other, _ := gitHolding(t, g, &gitCacheLink{})
	other.tidyGitCache(context.Background())
	other.wg.Wait()
	if calls, _, _, _ := g.seen(); calls != 2 {
		t.Errorf("a new link was tidied %d times in all, want it asked afresh", calls)
	}
}
