package machine

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// recordsStore gives the tasks it names their start record, as the store does.
type recordsStore struct {
	readStore
	locks map[domain.TaskID]*domain.Lock
}

func (s recordsStore) Load(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := s.readStore.Load(ctx, id)
	t.Lock = s.locks[id]
	return t, err
}

func TestAProtocol8MachineLeavesATaskWhosePromptIsTypedQueuedWithAReasonAndTakesTheNext(t *testing.T) {
	k, _ := lazyRig(t)
	k.h.proto, k.h.slots = wire.ProtoPrefetch, 1
	k.h.c.cfg.Store = recordsStore{readStore: k.h.c.cfg.Store.(readStore), locks: map[domain.TaskID]*domain.Lock{"t1": {PromptTyped: true}}}
	for _, id := range []domain.TaskID{"t1", "t2"} {
		if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: appRepo, Prompt: "p", By: "ann"}); err != nil {
			t.Fatal(err)
		}
	}
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("the task whose prompt is typed is %s on a protocol 8 machine (%q), want queued", got.State, got.Failure)
	}
	if n := k.notes("t1", domain.PhaseQueuedForRunner); n != 1 {
		t.Fatalf("the task has %d notes of why it waits, want one: %+v", n, k.mem.Events("t1"))
	}
	if got := k.load("t2"); got.State != domain.Running {
		t.Fatalf("the next task is %s, want running on the free slot", got.State)
	}
}

// Every new start record has its prompt typed, which new desk images need: a runner before term.tools leaves the task
// queued for one that has it.
func TestAProtocol8MachineLeavesANewTaskQueuedForARunnerThatTypesItsPrompt(t *testing.T) {
	k, _ := lazyRig(t)
	k.h.proto, k.h.slots = wire.ProtoPrefetch, 1
	k.h.c.cfg.Lock = func(_ context.Context, _ domain.Task, l domain.Lock) (*domain.Lock, error) { return &l, nil }
	if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: "t1", Repo: appRepo, Prompt: "p", By: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("a new task is %s on a protocol 8 machine (%q), want queued", got.State, got.Failure)
	}
	if n := k.notes("t1", domain.PhaseQueuedForRunner); n != 1 {
		t.Fatalf("the task has %d notes of why it waits, want one: %+v", n, k.mem.Events("t1"))
	}
}

func TestAProtocol7MachineLeavesAPerRepositoryTaskQueuedWithAReasonAndTakesTheNext(t *testing.T) {
	k, _ := lazyRig(t)
	k.h.proto, k.h.slots = wire.ProtoBoxExec, 1
	k.h.c.cfg.Store = recordsStore{readStore: k.h.c.cfg.Store.(readStore), locks: map[domain.TaskID]*domain.Lock{"t1": {Layout: domain.LayoutPerRepo}}}
	for _, id := range []domain.TaskID{"t1", "t2"} {
		if _, err := k.svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: appRepo, Prompt: "p", By: "ann"}); err != nil {
			t.Fatal(err)
		}
	}
	k.place()
	k.place()
	if got := k.load("t1"); got.State != domain.Queued {
		t.Fatalf("the per-repository task is %s on a protocol 7 machine (%q), want queued", got.State, got.Failure)
	}
	if n := k.notes("t1", domain.PhaseQueuedForRunner); n != 1 {
		t.Fatalf("the task has %d notes of why it waits after two placements, want one: %+v", n, k.mem.Events("t1"))
	}
	if got := k.load("t2"); got.State != domain.Running {
		t.Fatalf("the next task is %s, want running on the free slot", got.State)
	}
}
