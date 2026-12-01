package main

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func (h *fakeHost) ListGitCache(context.Context) ([]runner.GitMirror, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.mirrors), nil
}

func TestAGitCacheListAnswersEachMirrorTheHostHoldsWithItsFactsAndWhetherItIsBusy(t *testing.T) {
	g := newRig(t)
	filled := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	g.host.mirrors = []runner.GitMirror{
		{Row: domain.MirrorRow{Repo: shopRepo, Branch: "main", Tip: fakeTip, SizeBytes: 84_000_000, Packs: 3, FilledAt: filled, RefreshedAt: filled.Add(time.Hour), UsedAt: filled.Add(time.Hour), FirstFillSeconds: 802}, Busy: true},
		{Row: domain.MirrorRow{Repo: domain.Repo{Host: "github.com", Path: "example-org/docs"}, SizeBytes: 10, Failure: "the mirror has no complete fill"}},
	}
	s, stop := g.startFake()
	defer stop()
	var got wire.GitCacheListReply
	if err := call(g.ctx, s, wire.KindGitCacheList, wire.GitCacheList{}, &got); err != nil {
		t.Fatal(err)
	}
	want := []wire.GitMirror{
		{Repo: wire.Repo{Host: "github.com", Path: "example-org/shop-web"}, Branch: "main", Tip: string(fakeTip), SizeBytes: 84_000_000, Packs: 3, FilledAt: filled, RefreshedAt: filled.Add(time.Hour), FirstFillSeconds: 802, Busy: true},
		{Repo: wire.Repo{Host: "github.com", Path: "example-org/docs"}, SizeBytes: 10, Failure: "the mirror has no complete fill"},
	}
	if len(got.Mirrors) != len(want) {
		t.Fatalf("the list answered %+v, want %+v", got.Mirrors, want)
	}
	for i := range want {
		if !got.Mirrors[i].FilledAt.Equal(want[i].FilledAt) || !got.Mirrors[i].RefreshedAt.Equal(want[i].RefreshedAt) {
			t.Errorf("mirror %d has times %v and %v, want %v and %v", i, got.Mirrors[i].FilledAt, got.Mirrors[i].RefreshedAt, want[i].FilledAt, want[i].RefreshedAt)
		}
		got.Mirrors[i].FilledAt, got.Mirrors[i].RefreshedAt, want[i].FilledAt, want[i].RefreshedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
		if got.Mirrors[i] != want[i] {
			t.Errorf("mirror %d is %+v, want %+v", i, got.Mirrors[i], want[i])
		}
	}
}

func TestAGitCacheRemoveGivesTheHostTheRepositoriesAndAnswersWhichWentAndWhichABoxMounts(t *testing.T) {
	g := newRig(t)
	docs := domain.Repo{Host: "github.com", Path: "example-org/docs"}
	g.host.mirrorsBusy = []domain.Repo{docs}
	var logs lockedBuffer
	cfg := runnerConfig(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}, "")
	cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
	r := runner.New(cfg)
	ctx, cancel := context.WithCancel(g.ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	s, err := g.portal.Next(g.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got wire.GitCacheRemoveReply
	ask := wire.GitCacheRemove{Repos: []wire.Repo{{Host: "github.com", Path: "example-org/shop-web"}, {Host: "github.com", Path: "example-org/docs"}}}
	if err := call(g.ctx, s, wire.KindGitCacheRemove, ask, &got); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("the runner ended with %v", err)
	}
	if asked := g.host.removedMirrors(); len(asked) != 1 || !slices.Equal(asked[0], []domain.Repo{shopRepo, docs}) {
		t.Errorf("the host was asked to remove %v", asked)
	}
	if !slices.Equal(got.Gone, ask.Repos[:1]) || !slices.Equal(got.Busy, ask.Repos[1:]) {
		t.Errorf("the answer is %+v, want shop-web gone and docs busy", got)
	}
	for _, want := range []string{"removed a git mirror", "example-org/shop-web", "kept a git mirror a container mounts", "example-org/docs"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, logs.String())
		}
	}
}

func TestAGitCacheRemoveOfARepositoryWithNoPathIsRefusedAndRemovesNothing(t *testing.T) {
	g := newRig(t)
	s, stop := g.startFake()
	defer stop()
	err := call(g.ctx, s, wire.KindGitCacheRemove, wire.GitCacheRemove{Repos: []wire.Repo{{Host: "github.com"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), string(wire.CodeBadRequest)) {
		t.Errorf("the removal answered %v, want bad_request", err)
	}
	if asked := g.host.removedMirrors(); len(asked) != 0 {
		t.Errorf("the host was asked to remove %v", asked)
	}
}
