package machine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var docsRepo = domain.Repo{Host: "forge.example", Path: "acme/docs"}

// cloneLink answers forge.clone with reply and records what it was sent.
type cloneLink struct {
	*prefetchLink
	mu    sync.Mutex
	sent  []wire.ForgeClone
	reply wire.ForgeCloneReply
}

func (l *cloneLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op != wire.KindForgeClone {
		return l.prefetchLink.Open(ctx, op, body, out)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, body.(wire.ForgeClone))
	*out.(*wire.ForgeCloneReply) = l.reply
	return nopStream{}, nil
}

// grantedStore reads t1 with a read of acme/docs granted after it started, so its start record lacks acme/docs.
type grantedStore struct{ lockStore }

func (s grantedStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.lockStore.Load(ctx, id)
	t.Repos = append(t.Repos, domain.TaskRepo{Repo: docsRepo, Actions: readOnly})
	return t, err
}

// cloneRig is t1 running on a runner of proto, granted a read of acme/app at its start and of acme/docs since, whose
// start record the store reads.
func cloneRig(t *testing.T, proto int) (*recordRig, *cloneLink) {
	t.Helper()
	r := newRecordRig(t, wire.Proto, nil)
	r.startGranted(".")
	l := &cloneLink{prefetchLink: r.link, reply: wire.ForgeCloneReply{Dir: "docs", Commit: "d0c5d0c5d0c5"}}
	r.h.link, r.h.proto = l, proto
	r.h.c.cfg.Store = grantedStore{lockStore{readStore: r.h.c.cfg.Store.(readStore), lock: r.kept}}
	r.h.c.cfg.Cloned = func(_ context.Context, _ domain.TaskID, repo domain.Repo, commit domain.Commit) error {
		if _, err := r.kept.Cloned(repo, commit); err != nil {
			return fmt.Errorf("record: %w", err)
		}
		return nil
	}
	return r, l
}

func TestACloneOfARepositoryTheRecordLacksAsksTheRunnerAndRecordsTheCommitItCheckedOut(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	got, err := r.h.c.ForgeClone(context.Background(), "t1", docsRepo, "v1.2.0")
	if err != nil || got.Commit != "d0c5d0c5d0c5" || got.Dir != "docs" {
		t.Fatalf("ForgeClone gave %+v, %v", got, err)
	}
	if len(l.sent) != 1 {
		t.Fatalf("sent %+v, want one forge.clone", l.sent)
	}
	s := l.sent[0]
	want := wire.RepoStart{Repo: wire.Repo{Host: "forge.example", Path: "acme/docs"}, Ref: "v1.2.0"}
	if s.Task != "t1" || s.Run != 1 || s.Repo != want || s.Images == nil || s.Images.Box != lazyImages.Box {
		t.Errorf("forge.clone sent %+v, want the launch, the repository at the ref and the task's images", s)
	}
	if !r.kept.TreeOf(docsRepo) || r.kept.CommitOf(docsRepo) != "d0c5d0c5d0c5" {
		t.Errorf("the start record holds %+v, want acme/docs's tree at the commit checked out", r.kept.Repos)
	}
}

func TestALaterStartOfATaskWhoseRecordGainedACloneBringsItInAtTheRecordedCommit(t *testing.T) {
	kept := &domain.Lock{Layout: domain.LayoutPerRepo, Repos: []domain.LockRepo{{Repo: appRepo.String(), Commit: "c0ffee0", Tree: true}}}
	if _, err := kept.Cloned(docsRepo, "d0c5d0c5d0c5"); err != nil {
		t.Fatal(err)
	}
	r := newRecordRig(t, wire.Proto, kept)
	r.startGranted(".", "acme/docs")
	s := r.sentStart()
	if !s.Prefetch || len(s.Repos) != 2 || s.Repos[1].Repo.Path != "acme/docs" || s.Repos[1].Commit != "d0c5d0c5d0c5" {
		t.Fatalf("the start brings in %+v, want acme/docs at the commit its clone recorded", s.Repos)
	}
}

func TestACloneOfARecordedRepositorySendsItsCommitAndAnotherRefIsRefusedUnsent(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	if _, err := r.h.c.ForgeClone(context.Background(), "t1", appRepo, ""); err != nil {
		t.Fatal(err)
	}
	if len(l.sent) != 1 || l.sent[0].Repo.Commit != "c0ffee0" || l.sent[0].Repo.Ref != "" {
		t.Fatalf("sent %+v, want acme/app at its recorded commit", l.sent)
	}
	_, err := r.h.c.ForgeClone(context.Background(), "t1", appRepo, "main")
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "acme/app is recorded at c0ffee0") {
		t.Fatalf("a clone at another ref gave %v, want refused", err)
	}
	if len(l.sent) != 1 {
		t.Fatalf("sent %+v, want nothing more", l.sent)
	}
}

func TestACloneOnARunnerBeforeForgeCloneIsRefusedAsOldAndSendsNothing(t *testing.T) {
	r, l := cloneRig(t, wire.ProtoResultFiles)
	_, err := r.h.c.ForgeClone(context.Background(), "t1", docsRepo, "")
	if !errors.Is(err, domain.ErrOldRunner) || !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "protocol 10") {
		t.Fatalf("ForgeClone on a protocol 10 runner gave %v, want an old-runner refusal naming protocol 10", err)
	}
	if len(l.sent) != 0 || r.kept.TreeOf(docsRepo) {
		t.Fatalf("sent %+v and recorded %+v on a runner that cannot clone", l.sent, r.kept.Repos)
	}
	if got := r.load("t1").State; got != domain.Running {
		t.Fatalf("after the refused clone the task is %s, want running", got)
	}
}

func TestACloneOfATaskWithOneTreeAtWorkspaceIsRefused(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	r.kept.Layout = domain.LayoutRoot
	_, err := r.h.c.ForgeClone(context.Background(), "t1", docsRepo, "")
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "keeps one work tree at /workspace") {
		t.Fatalf("a clone of a root-layout task gave %v, want refused", err)
	}
	if len(l.sent) != 0 {
		t.Fatalf("sent %+v, want nothing", l.sent)
	}
}

func TestACloneOfARepositoryTheProxyWouldNotFetchGetsTheFourLinesAndSendsNothing(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	r.h.c.cfg.Readable = func(context.Context, domain.Task) ([]domain.Repo, error) { return []domain.Repo{appRepo}, nil }
	_, err := r.h.c.ForgeClone(context.Background(), "t1", docsRepo, "")
	tk := r.load("t1")
	lines := domain.ForgeRefusal(docsRepo, tk.SpecRef(), "forge_clone", docsRepo.String(), tk.ReadListReaches(docsRepo))
	if !errors.Is(err, domain.ErrRefused) || !strings.HasSuffix(err.Error(), lines) {
		t.Fatalf("a clone of a repository its proxy would not fetch gave %v, want the four lines %q", err, lines)
	}
	if len(l.sent) != 0 || r.kept.TreeOf(docsRepo) {
		t.Fatalf("sent %+v and recorded %+v for a repository the task may not read", l.sent, r.kept.Repos)
	}
}

func TestACloneOfTheRunRepositoryWithNoReadGoesOnlyWhenTheForgeServesItWithNoToken(t *testing.T) {
	for _, public := range []bool{true, false} {
		r, l := cloneRig(t, wire.Proto)
		r.h.c.cfg.Readable = func(context.Context, domain.Task) ([]domain.Repo, error) { return nil, nil }
		r.h.c.cfg.Public = func(_ context.Context, repo domain.Repo) (bool, error) { return public && repo == appRepo, nil }
		_, err := r.h.c.ForgeClone(context.Background(), "t1", appRepo, "")
		if (err == nil) != public || (len(l.sent) == 1) != public {
			t.Errorf("public %v: a clone of the run repository gave %v and sent %+v", public, err, l.sent)
		}
	}
}

// gatedCloneLink holds each forge.clone until gate closes, closing reached once one arrives, and gives up with its
// caller as a link does.
type gatedCloneLink struct {
	*cloneLink
	reached, gate chan struct{}
}

func (l *gatedCloneLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op == wire.KindForgeClone {
		close(l.reached)
		select {
		case <-l.gate:
		case <-ctx.Done():
			return nil, fmt.Errorf("the caller gave up: %w", ctx.Err())
		}
	}
	return l.cloneLink.Open(ctx, op, body, out)
}

func TestACloneWhoseCallerGaveUpStillRecordsTheCommitTheRunnerCheckedOut(t *testing.T) {
	r, l := cloneRig(t, wire.Proto)
	g := &gatedCloneLink{cloneLink: l, reached: make(chan struct{}), gate: make(chan struct{})}
	r.h.link = g
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() {
		_, err := r.h.c.ForgeClone(ctx, "t1", docsRepo, "")
		ended <- err
	}()
	<-g.reached
	cancel()
	close(g.gate)
	if err := <-ended; err != nil {
		t.Fatalf("the clone gave %v", err)
	}
	if !r.kept.TreeOf(docsRepo) || r.kept.CommitOf(docsRepo) != "d0c5d0c5d0c5" {
		t.Fatalf("the start record holds %+v, want acme/docs at the commit checked out after its caller gave up", r.kept.Repos)
	}
}
