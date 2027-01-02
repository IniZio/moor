package storetest

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// BoxStore keeps the Boxes people hold, one row each.
type BoxStore interface {
	// MakeBox stores a new held Box and gives it with its id and key. A name its owner holds already is domain.ErrExists.
	MakeBox(ctx context.Context, b domain.Box) (domain.Box, error)
	// BoxByKey reads the Box of a Docker key, domain.ErrNotFound when no row has it.
	BoxByKey(ctx context.Context, key domain.TaskID) (domain.Box, error)
	// BoxNamed reads the owner's Box of the name, one not deleted before the newest deleted one, domain.ErrNotFound when
	// they hold none.
	BoxNamed(ctx context.Context, owner domain.Person, name domain.BoxName) (domain.Box, error)
	// Boxes lists the owner's Boxes by name.
	Boxes(ctx context.Context, owner domain.Person) ([]domain.Box, error)
	// BoxesOn lists the Boxes on the host, oldest first.
	BoxesOn(ctx context.Context, host domain.RunnerID) ([]domain.Box, error)
	// SetBoxState records the Box's state and the host it lives on.
	SetBoxState(ctx context.Context, key domain.TaskID, host domain.RunnerID, state domain.HeldBoxState, at time.Time) error
	// ClaimBox gives the Box to task, only while no task has it and it is running or asleep: domain.ErrNotFound otherwise.
	// It raises the Box's holds by one.
	ClaimBox(ctx context.Context, key, task domain.TaskID, at time.Time) error
	// FreeBox takes the Box back from task, only while task is the one that has it: domain.ErrNotFound otherwise. It
	// raises the Box's holds by one and notes a use at at, so the Box sleeps no sooner than its sleep_after from then.
	FreeBox(ctx context.Context, key, task domain.TaskID, at time.Time) error
	// Save writes a task, and Load reads it back: a task started in a Box reads its Box.
	Save(ctx context.Context, w domain.TaskWrite) (domain.Task, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	// NoteBoxUse records a person's use of the Box at at, unless a later use is recorded.
	NoteBoxUse(ctx context.Context, key domain.TaskID, at time.Time) error
	// NoteHeldBox keeps n as the phase's note of the Box on host, unless it has one as new: domain.ErrNotFound when host has no such Box.
	NoteHeldBox(ctx context.Context, key domain.TaskID, host domain.RunnerID, phase string, n domain.BoxNote) error
	// DeleteBox removes the Box's row.
	DeleteBox(ctx context.Context, key domain.TaskID) error
	// MoveBox records the Box's state, and why when it failed, only while it is in from: domain.ErrNotFound otherwise.
	MoveBox(ctx context.Context, key domain.TaskID, from, to domain.HeldBoxState, reason string, at time.Time) error
	// AllBoxes lists every held Box, by owner then name.
	AllBoxes(ctx context.Context) ([]domain.Box, error)
	// StartBoxCommand keeps c as running in the Box, and of the Box's ended commands the newest alone.
	StartBoxCommand(ctx context.Context, key domain.TaskID, c domain.BoxCommand) error
	// EndBoxCommand records how a running command ended, and changes no other.
	EndBoxCommand(ctx context.Context, e domain.BoxExec, phase domain.CommandPhase, code int, at time.Time) error
	// BoxCommands lists the Box's kept commands, newest first.
	BoxCommands(ctx context.Context, key domain.TaskID) ([]domain.BoxCommand, error)
	// BoxesUsed gives the command of each Box that runs, or else the newest that ended at since or later.
	BoxesUsed(ctx context.Context, since time.Time) (map[domain.TaskID]domain.BoxCommand, error)
	// UnendedBoxCommands lists the commands started before before that read as running in the running Boxes on the host.
	UnendedBoxCommands(ctx context.Context, host domain.RunnerID, before time.Time) ([]domain.BoxExec, error)
	// QueuedIn lists the queued tasks started in a Box on the host, oldest first.
	QueuedIn(ctx context.Context, host domain.RunnerID) ([]domain.Task, error)
}

// RunBoxes runs every held Box case on a fresh store.
func RunBoxes(t *testing.T, fresh func(t *testing.T) BoxStore) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, BoxStore)
	}{
		{"a made Box reads back by key, by name and in lists", boxReadsBack},
		{"a Box made for a repository keeps it", boxKeepsRepo},
		{"a name is one per owner and shared across owners", boxNames},
		{"a Box keeps its state, host and task", boxMoves},
		{"a deleted Box goes alone", boxDeletes},
		{"a Box marked deleted frees its name and keeps its row", boxDeletedFreesName},
		{"a missing Box is not found", boxMissing},
		{"a Box moves only from the state it is in, with its reason", boxMovesFrom},
		{"every Box lists by owner then name", boxesAll},
		{"a Box keeps its newest use", boxUse},
		{"a Box keeps the newest note of each phase", boxNotes},
		{"a Box takes no note from a host it is not on", boxNotesOfAnotherHost},
		{"a Box's command runs until its one end", boxCommandEnds},
		{"a Box keeps its newest commands and every one that runs", boxCommandsKept},
		{"a Box is used by its running command, else its last", boxesUsed},
		{"two claims of one Box give it to one task", boxClaimedOnce},
		{"a Box not running or asleep is not claimed", boxClaimNeedsARunningBox},
		{"only the task that has a Box frees it", boxFreedByItsTask},
		{"a Box counts every claim and free in its holds", boxHolds},
		{"a task reads the Box it started in, none once the Box is deleted", boxOfATask},
		{"the queued tasks in a host's Boxes list oldest first, no other task", queuedInBoxes},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, fresh(t))
		})
	}
}

var boxAt = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

func makeBox(t *testing.T, s BoxStore, owner domain.Person, name domain.BoxName) domain.Box {
	t.Helper()
	b, err := s.MakeBox(context.Background(), domain.Box{Owner: owner, Name: name, State: domain.HeldBoxCreating, SleepAfter: time.Hour, CreatedAt: boxAt, ChangedAt: boxAt})
	if err != nil {
		t.Fatalf("make %s's Box %s: %v", owner, name, err)
	}
	return b
}

func boxKeepsRepo(t *testing.T, s BoxStore) {
	ctx := context.Background()
	repo := domain.Repo{Host: "github.com", Path: "acme/shop"}
	b, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "shop", Repo: repo, State: domain.HeldBoxCreating, CreatedAt: boxAt, ChangedAt: boxAt})
	if err != nil || b.Repo != repo {
		t.Fatalf("made %+v, %v, want repository %s", b, err, repo)
	}
	if got, err := s.BoxByKey(ctx, b.Key); err != nil || got.Repo != repo {
		t.Fatalf("read back %+v, %v, want repository %s", got, err, repo)
	}
}

func boxReadsBack(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	want := domain.Box{ID: b.ID, Key: domain.HeldBoxKey(b.ID), Owner: "kai", Name: "api", State: domain.HeldBoxCreating, SleepAfter: time.Hour, CreatedAt: boxAt, ChangedAt: boxAt}
	if b.ID == 0 || !reflect.DeepEqual(b, want) {
		t.Fatalf("made %+v, want %+v", b, want)
	}
	byKey, err := s.BoxByKey(ctx, b.Key)
	if err != nil || !reflect.DeepEqual(byKey, want) {
		t.Errorf("by key %+v, %v", byKey, err)
	}
	named, err := s.BoxNamed(ctx, "kai", "api")
	if err != nil || !reflect.DeepEqual(named, want) {
		t.Errorf("by name %+v, %v", named, err)
	}
	web := makeBox(t, s, "kai", "web")
	makeBox(t, s, "ann", "api")
	list, err := s.Boxes(ctx, "kai")
	if err != nil || len(list) != 2 || list[0].Key != b.Key || list[1].Key != web.Key {
		t.Errorf("kai's Boxes %+v, %v, want api then web", list, err)
	}
}

func boxNames(t *testing.T, s BoxStore) {
	ctx := context.Background()
	kai := makeBox(t, s, "kai", "api")
	_, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", State: domain.HeldBoxCreating, CreatedAt: boxAt, ChangedAt: boxAt})
	if !errors.Is(err, domain.ErrExists) {
		t.Errorf("a second Box api of kai: %v, want it exists", err)
	}
	ann := makeBox(t, s, "ann", "api")
	if ann.Key == kai.Key {
		t.Errorf("ann's Box api has kai's key %s", kai.Key)
	}
	got, err := s.BoxNamed(ctx, "ann", "api")
	if err != nil || got.Key != ann.Key {
		t.Errorf("ann's Box api reads %+v, %v", got, err)
	}
}

func boxMoves(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	other := makeBox(t, s, "ann", "db")
	later := boxAt.Add(time.Minute)
	if err := s.SetBoxState(ctx, b.Key, "m1", domain.HeldBoxRunning, later); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBoxState(ctx, other.Key, "m2", domain.HeldBoxRunning, later); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimBox(ctx, b.Key, "12", later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := s.BoxByKey(ctx, b.Key)
	if err != nil || got.Host != "m1" || got.State != domain.HeldBoxRunning || got.Task != "12" || !got.ChangedAt.Equal(later.Add(time.Minute)) || !got.CreatedAt.Equal(boxAt) {
		t.Fatalf("after the moves %+v, %v", got, err)
	}
	on, err := s.BoxesOn(ctx, "m1")
	if err != nil || len(on) != 1 || on[0].Key != b.Key {
		t.Errorf("on m1 %+v, %v, want kai's api alone", on, err)
	}
	if err := s.FreeBox(ctx, b.Key, "12", later); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.BoxByKey(ctx, b.Key); got.Task != "" {
		t.Errorf("the task left, yet %q works in it", got.Task)
	}
}

func boxDeletes(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	other := makeBox(t, s, "ann", "db")
	if err := s.DeleteBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BoxByKey(ctx, b.Key); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a deleted Box reads %v", err)
	}
	if _, err := s.BoxByKey(ctx, other.Key); err != nil {
		t.Errorf("another Box went with it: %v", err)
	}
}

func boxDeletedFreesName(t *testing.T, s BoxStore) {
	ctx := context.Background()
	old := makeBox(t, s, "kai", "api")
	if err := s.SetBoxState(ctx, old.Key, "m1", domain.HeldBoxDeleted, boxAt); err != nil {
		t.Fatal(err)
	}
	if got, err := s.BoxNamed(ctx, "kai", "api"); err != nil || got.Key != old.Key {
		t.Errorf("by the name of a deleted Box: %+v, %v, want it", got, err)
	}
	again := makeBox(t, s, "kai", "api")
	if got, err := s.BoxNamed(ctx, "kai", "api"); err != nil || got.Key != again.Key {
		t.Errorf("api reads %+v, %v, want the new Box %s", got, err, again.Key)
	}
	if got, err := s.BoxByKey(ctx, old.Key); err != nil || got.State != domain.HeldBoxDeleted {
		t.Errorf("the deleted Box reads %+v, %v, want its row kept until its host stops it", got, err)
	}
	if _, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", State: domain.HeldBoxCreating, CreatedAt: boxAt, ChangedAt: boxAt}); !errors.Is(err, domain.ErrExists) {
		t.Errorf("a third Box api of kai: %v, want it exists", err)
	}
}

func boxMissing(t *testing.T, s BoxStore) {
	ctx := context.Background()
	key := domain.HeldBoxKey(999)
	if _, err := s.BoxNamed(ctx, "kai", "api"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("by name: %v", err)
	}
	if _, err := s.BoxByKey(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("by key: %v", err)
	}
	for name, err := range map[string]error{
		"state":  s.SetBoxState(ctx, key, "m1", domain.HeldBoxRunning, boxAt),
		"claim":  s.ClaimBox(ctx, key, "12", boxAt),
		"free":   s.FreeBox(ctx, key, "12", boxAt),
		"delete": s.DeleteBox(ctx, key),
	} {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: %v, want not found", name, err)
		}
	}
	if list, err := s.Boxes(ctx, "kai"); err != nil || len(list) != 0 {
		t.Errorf("no Boxes lists %+v, %v", list, err)
	}
}

func boxMovesFrom(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	later := boxAt.Add(time.Minute)
	if err := s.MoveBox(ctx, b.Key, domain.HeldBoxCreating, domain.HeldBoxFailed, "no image", later); err != nil {
		t.Fatal(err)
	}
	got, err := s.BoxByKey(ctx, b.Key)
	if err != nil || got.State != domain.HeldBoxFailed || got.Reason != "no image" || !got.ChangedAt.Equal(later) {
		t.Fatalf("after the move %+v, %v, want failed with its reason", got, err)
	}
	if err := s.MoveBox(ctx, b.Key, domain.HeldBoxCreating, domain.HeldBoxRunning, "", later); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a move from creating of a failed Box: %v, want not found", err)
	}
	if got, _ := s.BoxByKey(ctx, b.Key); got.State != domain.HeldBoxFailed {
		t.Errorf("the refused move left it %s", got.State)
	}
}

func boxesAll(t *testing.T, s BoxStore) {
	ctx := context.Background()
	makeBox(t, s, "kai", "web")
	makeBox(t, s, "ann", "db")
	makeBox(t, s, "kai", "api")
	list, err := s.AllBoxes(ctx)
	var got []string
	for _, b := range list {
		got = append(got, string(b.Owner)+"/"+string(b.Name))
	}
	if want := []string{"ann/db", "kai/api", "kai/web"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("every Box %v, %v, want %v", got, err, want)
	}
}

func boxUse(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	if !b.UsedAt.IsZero() {
		t.Fatalf("a new Box reads used at %v, want never", b.UsedAt)
	}
	later := boxAt.Add(time.Hour)
	for _, at := range []time.Time{later, boxAt.Add(time.Minute)} {
		if err := s.NoteBoxUse(ctx, b.Key, at); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.BoxByKey(ctx, b.Key); err != nil || !got.UsedAt.Equal(later) {
		t.Fatalf("after uses at +1h then +1m the Box reads %v, %v, want +1h", got.UsedAt, err)
	}
	if err := s.NoteBoxUse(ctx, "box-999", later); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("use of a missing Box: %v, want not found", err)
	}
}

func boxNotes(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := runningBox(t, s, "api")
	if b, err := s.BoxByKey(ctx, b.Key); err != nil || len(b.Notes) != 0 {
		t.Fatalf("a new Box has notes %v, %v, want none", b.Notes, err)
	}
	note := func(detail string, after time.Duration) domain.BoxNote {
		return domain.BoxNote{Detail: detail, At: boxAt.Add(after)}
	}
	want := map[string]domain.BoxNote{}
	for _, phase := range domain.BoxNotes {
		for _, n := range []domain.BoxNote{note("first", time.Minute), note("newest", time.Hour), note("first", time.Minute), note("as new", time.Hour)} {
			if err := s.NoteHeldBox(ctx, b.Key, "m1", phase, n); err != nil {
				t.Fatal(err)
			}
		}
		want[phase] = note("newest", time.Hour)
	}
	if got, err := s.BoxByKey(ctx, b.Key); err != nil || !reflect.DeepEqual(got.Notes, want) {
		t.Fatalf("the Box has notes %v, %v, want %v", got.Notes, err, want)
	}
}

func boxNotesOfAnotherHost(t *testing.T, s BoxStore) {
	b := runningBox(t, s, "api")
	for key, host := range map[domain.TaskID]domain.RunnerID{b.Key: "m2", "box-999": "m1"} {
		if err := s.NoteHeldBox(context.Background(), key, host, domain.PhaseDisk, domain.BoxNote{Detail: "other", At: boxAt}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a note of %s from %s: %v, want not found", key, host, err)
		}
	}
}

func runningBox(t *testing.T, s BoxStore, name domain.BoxName) domain.Box {
	t.Helper()
	b := makeBox(t, s, "kai", name)
	if err := s.SetBoxState(context.Background(), b.Key, "m1", domain.HeldBoxRunning, boxAt); err != nil {
		t.Fatal(err)
	}
	return b
}

func boxClaimedOnce(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := runningBox(t, s, "api")
	tasks := []domain.TaskID{"11", "12", "13", "14"}
	errs := make([]error, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.ClaimBox(ctx, b.Key, task, boxAt.Add(time.Minute))
		}()
	}
	wg.Wait()
	won := -1
	for i, err := range errs {
		switch {
		case err == nil && won < 0:
			won = i
		case err == nil:
			t.Errorf("tasks %s and %s both took the Box", tasks[won], tasks[i])
		case !errors.Is(err, domain.ErrNotFound):
			t.Errorf("task %s lost with %v, want not found", tasks[i], err)
		}
	}
	got, err := s.BoxByKey(ctx, b.Key)
	if won < 0 || err != nil || got.Task != tasks[won] {
		t.Fatalf("after four claims the Box reads %+v, %v, want task %v working in it", got, err, won)
	}
}

func boxClaimNeedsARunningBox(t *testing.T, s BoxStore) {
	ctx := context.Background()
	asleep := runningBox(t, s, "sleeper")
	if err := s.MoveBox(ctx, asleep.Key, domain.HeldBoxRunning, domain.HeldBoxAsleep, "", boxAt); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimBox(ctx, asleep.Key, "12", boxAt.Add(time.Minute)); err != nil {
		t.Errorf("a claim of an asleep Box: %v, want it taken", err)
	}
	for _, state := range []domain.HeldBoxState{domain.HeldBoxCreating, domain.HeldBoxStopped, domain.HeldBoxFailed, domain.HeldBoxDeleted} {
		b := makeBox(t, s, "kai", domain.BoxName("is-"+string(state)))
		if err := s.SetBoxState(ctx, b.Key, "m1", state, boxAt); err != nil {
			t.Fatal(err)
		}
		if err := s.ClaimBox(ctx, b.Key, "12", boxAt.Add(time.Minute)); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a claim of a %s Box: %v, want not found", state, err)
		}
		if got, _ := s.BoxByKey(ctx, b.Key); got.Task != "" || got.Holds != 0 || !got.ChangedAt.Equal(boxAt) {
			t.Errorf("a refused claim of a %s Box left %+v, want it as it was", state, got)
		}
	}
}

func boxFreedByItsTask(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := runningBox(t, s, "api")
	if err := s.ClaimBox(ctx, b.Key, "12", boxAt); err != nil {
		t.Fatal(err)
	}
	later := boxAt.Add(time.Minute)
	for name, task := range map[string]domain.TaskID{"another task": "13", "no task": ""} {
		if err := s.FreeBox(ctx, b.Key, task, later); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("a free by %s: %v, want not found", name, err)
		}
	}
	if got, _ := s.BoxByKey(ctx, b.Key); got.Task != "12" || got.Holds != 1 || !got.ChangedAt.Equal(boxAt) {
		t.Fatalf("refused frees left %+v, want task 12 working in it with 1 hold", got)
	}
	if err := s.ClaimBox(ctx, b.Key, "13", later); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a claim of a Box task 12 has: %v, want not found", err)
	}
	if err := s.FreeBox(ctx, b.Key, "12", later); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.BoxByKey(ctx, b.Key); !got.UsedAt.Equal(later) {
		t.Errorf("a Box given back reads used at %v, want the give-back, %v", got.UsedAt, later)
	}
	if err := s.FreeBox(ctx, b.Key, "12", later); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a second free by task 12: %v, want not found", err)
	}
}

func boxHolds(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := runningBox(t, s, "api")
	steps := []struct {
		name string
		do   func() error
	}{
		{"made", func() error { return nil }},
		{"claimed", func() error { return s.ClaimBox(ctx, b.Key, "12", boxAt) }},
		{"freed", func() error { return s.FreeBox(ctx, b.Key, "12", boxAt) }},
		{"claimed again", func() error { return s.ClaimBox(ctx, b.Key, "13", boxAt) }},
	}
	for want, step := range steps {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got, err := s.BoxByKey(ctx, b.Key); err != nil || got.Holds != int64(want) {
			t.Errorf("a Box %s holds %d, %v, want %d", step.name, got.Holds, err, want)
		}
	}
}

func boxOfATask(t *testing.T, s BoxStore) {
	ctx := context.Background()
	b := makeBox(t, s, "kai", "api")
	in, out := person("in"), person("out")
	in.InBox = b.Key
	for _, task := range []domain.Task{in, out} {
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Load(ctx, "in"); err != nil || got.InBox != b.Key {
		t.Errorf("the task started in Box %s reads %q, %v", b.Key, got.InBox, err)
	}
	if got, err := s.Load(ctx, "out"); err != nil || got.InBox != "" {
		t.Errorf("a task started in no Box reads %q, %v", got.InBox, err)
	}
	if err := s.DeleteBox(ctx, b.Key); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(ctx, "in"); err != nil || got.InBox != "" {
		t.Errorf("after its Box was deleted the task reads %q, %v, want none", got.InBox, err)
	}
}

func queuedInBoxes(t *testing.T, s BoxStore) {
	ctx := context.Background()
	here, there := runningBox(t, s, "api"), makeBox(t, s, "kai", "web")
	if err := s.SetBoxState(ctx, there.Key, "m2", domain.HeldBoxRunning, boxAt); err != nil {
		t.Fatal(err)
	}
	tasks := []domain.Task{person("b"), person("a"), person("other"), person("plain"), person("ran")}
	for i, key := range []domain.TaskID{here.Key, here.Key, there.Key, "", here.Key} {
		tasks[i].InBox, tasks[i].CreatedAt = key, boxAt.Add(-time.Duration(i)*time.Minute)
	}
	tasks[4].State = domain.Running
	for _, task := range tasks {
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.QueuedIn(ctx, "m1")
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Errorf("queued in m1's Boxes: %+v, %v, want a then b", got, err)
	}
}
