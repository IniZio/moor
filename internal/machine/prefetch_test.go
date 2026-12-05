package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

var (
	appRepo  = domain.Repo{Host: "forge.example", Path: "acme/app"}
	readOnly = []domain.ForgeAction{domain.ForgeRead}
)

// prefetchLink is a runner that answers a prefetch start with a commit per repository it was sent.
type prefetchLink struct{ *boxLink }

func (l *prefetchLink) Open(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	st, err := l.boxLink.Open(ctx, op, body, out)
	if s, ok := body.(wire.TaskStart); ok && err == nil && s.Prefetch {
		got := &wire.Prefetched{}
		for i, r := range s.Repos {
			got.Commits = append(got.Commits, wire.RepoCommit{Repo: r.Repo, Commit: "c0ffee" + string(rune('0'+i))})
		}
		out.(*wire.TaskStartReply).Prefetched = got
	}
	return st, err
}

// lockStore gives every task it loads the start record lock, as the store does.
type lockStore struct {
	readStore
	lock *domain.Lock
}

func (s lockStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.readStore.Load(ctx, id)
	t.Lock = s.lock
	return t, err
}

// recordRig is a lazy rig whose runner speaks proto, whose start record is kept, or is kept when given, and whose
// filled commits are collected.
type recordRig struct {
	*keepRig
	link   *prefetchLink
	kept   *domain.Lock
	filled []domain.Started
}

func newRecordRig(t *testing.T, proto int, kept *domain.Lock) *recordRig {
	t.Helper()
	k, bl := lazyRig(t)
	r := &recordRig{keepRig: k, link: &prefetchLink{bl}, kept: kept}
	k.h.link, k.h.proto = r.link, proto
	cfg := &k.h.c.cfg
	cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) {
		if r.kept == nil {
			r.kept = &l
		}
		return r.kept, nil
	}
	cfg.Readable = func(_ context.Context, t domain.Task) ([]domain.Repo, error) {
		reads := domain.NewReadSet(t.Repo, nil, nil).WithGrants(t.Repos)
		p := domain.Policy{Allowed: reads.Repos(), Ungranted: domain.Ungranted{Credentials: []string{"app"}, Granted: t.GrantedIn(reads)}}
		var out []domain.Repo
		for _, x := range t.Repos {
			if p.FetchesWithCredentials(x.Repo) {
				out = append(out, x.Repo)
			}
		}
		return out, nil
	}
	cfg.FillLock = func(_ context.Context, _ domain.TaskID, s domain.Started) error {
		r.filled = append(r.filled, s)
		r.kept.Fill(s)
		return nil
	}
	return r
}

// startGranted starts t1 on acme/app, granting a read of each repository in reads, "." standing for acme/app.
func (r *recordRig) startGranted(reads ...string) {
	r.t.Helper()
	var grants []domain.ForgeGrant
	for _, g := range reads {
		if g == "." {
			grants = append(grants, domain.ForgeGrant{Here: true, Actions: readOnly})
			continue
		}
		grants = append(grants, domain.ForgeGrant{Repo: domain.Repo{Host: "forge.example", Path: domain.RepoPath(g)}, Actions: readOnly})
	}
	ctx := context.Background()
	in := task.StartInput{ID: "t1", Repo: appRepo, Prompt: "p", By: "ann", Forge: grants}
	if _, err := r.svc.StartByPerson(ctx, in); err != nil {
		r.t.Fatal(err)
	}
	out, err := r.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r1"})
	if err != nil {
		r.t.Fatal(err)
	}
	r.h.start(ctx, out.Task)
}

func (r *recordRig) sentStart() wire.TaskStart {
	r.t.Helper()
	if len(r.keepRig.link.starts) != 1 {
		r.t.Fatalf("%d starts sent, want 1", len(r.keepRig.link.starts))
	}
	return r.keepRig.link.starts[0]
}

func TestAStartOnAPrefetchRunnerRecordsTheLayoutSendsEachGrantedRepositoryAndRecordsEachCommit(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	r.startGranted(".", "acme/lib")
	s := r.sentStart()
	if !s.Prefetch || len(s.Repos) != 2 || s.Repos[0].Repo.Path != "acme/app" || s.Repos[1].Repo.Path != "acme/lib" {
		t.Fatalf("the start is prefetch %v with %+v, want acme/app and acme/lib", s.Prefetch, s.Repos)
	}
	if r.kept.Layout != domain.LayoutPerRepo {
		t.Fatalf("the record's layout is %q, want per-repo", r.kept.Layout)
	}
	if got := r.kept.Repos; len(got) != 2 || got[0].Commit != "c0ffee0" || got[1].Commit == "" {
		t.Fatalf("the record holds %+v, want both repositories' commits", got)
	}
	if got := r.load("t1").State; got != domain.Running {
		t.Fatalf("the task is %s, want running", got)
	}
}

func TestAPrefetchStartSendsNoRepositoryItWasNotGrantedARead(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	r.startGranted()
	if s := r.sentStart(); !s.Prefetch || len(s.Repos) != 0 {
		t.Fatalf("a start with no grant sent prefetch %v with %+v, want none", s.Prefetch, s.Repos)
	}
}

func TestAStartOnAProtocol7RunnerRunsAsBefore(t *testing.T) {
	r := newRecordRig(t, wire.ProtoBoxExec, nil)
	r.startGranted(".", "acme/lib")
	if s := r.sentStart(); s.Prefetch || !s.LazyBox || s.Repos != nil {
		t.Fatalf("the start is %+v, want the lazy one of before", s)
	}
	if r.kept.Layout != domain.LayoutRoot {
		t.Fatalf("the record's layout is %q, want the tree at /workspace", r.kept.Layout)
	}
}

func TestAStartOfAnOldLayoutRecordRunsAsBeforeOnAPrefetchRunner(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, &domain.Lock{Repos: []domain.LockRepo{{Repo: appRepo.String(), Commit: "8d1e04f9"}}})
	r.startGranted(".", "acme/lib")
	if s := r.sentStart(); s.Prefetch || !s.LazyBox || s.Commit != "" {
		t.Fatalf("the start is %+v, want the lazy one of before", s)
	}
}

func TestAPerRepositoryRecordIsRefusedByAProtocol7Runner(t *testing.T) {
	r := newRecordRig(t, wire.ProtoBoxExec, &domain.Lock{Layout: domain.LayoutPerRepo})
	r.startGranted(".")
	if n := len(r.keepRig.link.starts); n != 0 {
		t.Fatalf("%d starts sent to a runner that cannot lay the trees out, want none", n)
	}
	if got := r.load("t1").State; got == domain.Running {
		t.Fatal("the task runs on a runner that cannot lay its trees out")
	}
}

func TestABoxOfAPerRepositoryTaskStartsInItsRepositorysTreeAtTheRecordedCommit(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	r.startGranted(".", "acme/lib")
	r.h.c.cfg.Store = lockStore{readStore: r.h.c.cfg.Store.(readStore), lock: r.kept}
	out := r.ensure("t1")
	starts := r.link.sent()
	if len(starts) != 1 || starts[0].Spec == nil || starts[0].Spec.Dir != "app" || starts[0].Spec.Commit != "c0ffee0" || starts[0].Spec.Repo.Path != "acme/app" {
		t.Fatalf("box.start sent %+v, want acme/app in app at the recorded commit", starts)
	}
	if out.Tree != "/workspace/app" {
		t.Fatalf("the Box's tree is %s, want /workspace/app", out.Tree)
	}
}

func TestABoxOfATaskWithNoReadOfItsRepositoryStartsEmptyInWorkspace(t *testing.T) {
	r := newRecordRig(t, wire.ProtoPrefetch, nil)
	r.startGranted("acme/lib")
	r.h.c.cfg.Store = lockStore{readStore: r.h.c.cfg.Store.(readStore), lock: r.kept}
	out := r.ensure("t1")
	starts := r.link.sent()
	if len(starts) != 1 || starts[0].Spec == nil || starts[0].Spec.Repo != (wire.Repo{}) || starts[0].Spec.Dir != "" {
		t.Fatalf("box.start sent %+v, want a Box with no tree", starts)
	}
	if out.Tree != "/workspace" {
		t.Fatalf("the Box's tree is %s, want /workspace", out.Tree)
	}
}
