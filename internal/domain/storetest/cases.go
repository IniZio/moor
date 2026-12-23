package storetest

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func roundTrip(t *testing.T, s Subject) {
	ctx := context.Background()
	in := full("t1")
	saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: in, Create: true, Events: eventsFrom("t1", 1, 2)})
	if err != nil {
		t.Fatal(err)
	}
	want := in
	want.Version = 1
	sameTask(t, "saved", saved, want)
	sameTask(t, "loaded", load(t, s, "t1"), want)
	key, _ := in.Key()
	byKey, err := s.Store.ByKey(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	sameTask(t, "by key", byKey, want)
	sameEvents(t, "events", events(t, s, "t1"), eventsFrom("t1", 1, 2))
}

func plainPrompt(t *testing.T, s Subject) {
	marked := person("p")
	marked.Prepare = &domain.Prepare{Machine: "m1", Key: "k1", Setup: "make setup"}
	create(t, s, marked)
	if got := load(t, s, "p").Prepare; got == nil || *got != *marked.Prepare {
		t.Errorf("the mark of a Prepare task came back as %+v", got)
	}
	a, b := create(t, s, person("a")), create(t, s, person("b"))
	if a.Event != nil || b.Event != nil || a.Spec != nil || b.Spec != nil || a.Flow(nil) != domain.Plain {
		t.Errorf("a plain-prompt task came back with a spec %+v or an event %+v", a.Spec, a.Event)
	}
	if _, ok := load(t, s, "a").Key(); ok {
		t.Error("a plain-prompt task has no key")
	}
}

func reviewPrompt(t *testing.T, s Subject) {
	in := person("t1")
	in.ReviewPrompt = "check it"
	in.Version = create(t, s, in).Version
	sameTask(t, "loaded", load(t, s, "t1"), in)
	if none := create(t, s, person("t2")); none.ReviewPrompt != "" {
		t.Errorf("a task with no review prompt came back with %q", none.ReviewPrompt)
	}
}

func missing(t *testing.T, s Subject) {
	ctx := context.Background()
	_, err := s.Store.Load(ctx, "nope")
	wantErr(t, "load", err, domain.ErrNotFound)
	_, err = s.Store.ByKey(ctx, domain.TaskKey{Repo: shop, Spec: "review", Source: "forge", Group: "g", Rev: "nope"})
	wantErr(t, "by key", err, domain.ErrNotFound)
	_, err = s.Store.Save(ctx, domain.TaskWrite{Task: person("nope")})
	wantErr(t, "save", err, domain.ErrNotFound)
	if v, err := s.Store.Versions(ctx, "nope"); err != nil || len(v) != 0 {
		t.Errorf("versions of no task = %v, %v", v, err)
	}
}

func duplicates(t *testing.T, s Subject) {
	ctx := context.Background()
	create(t, s, evented("t1", "r1"))
	cases := map[string]domain.Task{"same id": evented("t1", "r2"), "same key": evented("t2", "r1")}
	for name, task := range cases {
		_, err := s.Store.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: eventsFrom(task.ID, 1, 1)})
		wantErr(t, name, err, domain.ErrExists)
	}
	other := evented("t3", "r1")
	other.Repo.Path = "blog"
	create(t, s, other)
	otherHost := evented("t5", "r1")
	otherHost.Repo.Host = "other.example"
	create(t, s, otherHost)
	otherSpec := evented("t4", "r1")
	otherSpec.Spec = &domain.Spec{Name: "nightly", File: "specs/nightly.yaml"}
	create(t, s, otherSpec)
	if _, err := s.Store.Load(ctx, "t2"); err == nil {
		t.Error("a refused create left a task behind")
	}
	if rows, _ := s.Events(ctx, "t2"); len(rows) != 0 {
		t.Errorf("a refused create left %d events", len(rows))
	}
}

func staleVersion(t *testing.T, s Subject) {
	ctx := context.Background()
	first := create(t, s, person("t1"))
	next := first
	next.State, next.LastSeq = domain.Starting, 2
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: next, Events: eventsFrom("t1", 2, 2)}); err != nil {
		t.Fatal(err)
	}
	late := first
	late.State, late.LastSeq = domain.Cancelled, 2
	_, err := s.Store.Save(ctx, domain.TaskWrite{Task: late, Events: eventsFrom("t1", 2, 2)})
	wantErr(t, "late writer", err, domain.ErrStaleVersion)
	if got := load(t, s, "t1"); got.State != domain.Starting || got.Version != 2 {
		t.Errorf("stored %v at version %d", got.State, got.Version)
	}
	if rows := events(t, s, "t1"); len(rows) != 2 {
		t.Errorf("%d events, want 2", len(rows))
	}
}

func versionBumps(t *testing.T, s Subject) {
	cur := create(t, s, person("t1"))
	for want := int64(2); want <= 4; want++ {
		saved, err := s.Store.Save(context.Background(), domain.TaskWrite{Task: cur})
		if err != nil || saved.Version != want {
			t.Fatalf("version = %d, %v, want %d", saved.Version, err, want)
		}
		cur = saved
	}
}

func badEvents(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	gap, short, foreign := cur, cur, cur
	gap.LastSeq, short.LastSeq, foreign.LastSeq = 3, 5, 2
	other := event("t9", 2)
	cases := map[string]domain.TaskWrite{
		"a seq gap":        {Task: gap, Events: eventsFrom("t1", 3, 3)},
		"last_seq too far": {Task: short, Events: eventsFrom("t1", 2, 2)},
		"another task":     {Task: foreign, Events: []domain.EventRow{other}},
		"a repeated seq":   {Task: cur, Events: eventsFrom("t1", 1, 1)},
	}
	for name, w := range cases {
		if _, err := s.Store.Save(ctx, w); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if got := load(t, s, "t1"); got.Version != 1 || got.LastSeq != 1 {
		t.Errorf("a refused write changed the task: %+v", got)
	}
	sameEvents(t, "events", events(t, s, "t1"), eventsFrom("t1", 1, 1))
}

func resultVersions(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	for n := 1; n <= 3; n++ {
		r := domain.ResultVersion{N: n, EntryURL: "u", Line: "l", Digest: string(rune('a' + n)), PublishedAt: at(int64(n))}
		saved, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &r})
		if err != nil {
			t.Fatal(err)
		}
		cur = saved
	}
	got, err := s.Store.Versions(ctx, "t1")
	if err != nil || len(got) != 3 {
		t.Fatalf("versions = %v, %v", got, err)
	}
	for i, v := range got {
		if v.N != i+1 || v.Task != "t1" || v.EntryURL != "u" || v.Line != "l" || !v.PublishedAt.Equal(at(int64(i+1))) {
			t.Errorf("version %d = %+v", i, v)
		}
	}
	wrong := domain.ResultVersion{N: 9, Digest: "z"}
	_, err = s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &wrong})
	wantErr(t, "a gap in N", err, domain.ErrExists)
}

func refusedResultUndoesWrite(t *testing.T, s Subject) {
	ctx := context.Background()
	cur := create(t, s, person("t1"))
	first := domain.ResultVersion{N: 1, Digest: "d"}
	cur, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur, Result: &first})
	if err != nil {
		t.Fatal(err)
	}
	again := cur
	again.State, again.LastSeq = domain.Done, 2
	repeat := domain.ResultVersion{N: 2, Digest: "d"}
	_, err = s.Store.Save(ctx, domain.TaskWrite{Task: again, Events: eventsFrom("t1", 2, 2), Result: &repeat})
	wantErr(t, "the same digest", err, domain.ErrExists)
	if got := load(t, s, "t1"); got.State != domain.Queued || got.Version != cur.Version || got.LastSeq != 1 {
		t.Errorf("a refused result left %+v", got)
	}
	if rows := events(t, s, "t1"); len(rows) != 1 {
		t.Errorf("a refused result left %d events", len(rows))
	}
	if v, _ := s.Store.Versions(ctx, "t1"); len(v) != 1 {
		t.Errorf("%d versions, want 1", len(v))
	}
}

func liveInGroup(t *testing.T, s Subject) {
	mk := func(id domain.TaskID, rev domain.Revision, created int64, state domain.State, edit func(*domain.Task)) {
		task := evented(id, rev)
		task.CreatedAt, task.State = at(created), state
		if edit != nil {
			edit(&task)
		}
		create(t, s, task)
	}
	mk("a", "r1", 2, domain.Queued, nil)
	mk("b", "r2", 1, domain.Running, nil)
	mk("c", "r3", 3, domain.Done, nil)
	mk("d", "r4", 4, domain.Delivering, func(x *domain.Task) { x.Event.Group = "other" })
	mk("e", "r5", 5, domain.Queued, func(x *domain.Task) { x.Repo.Path = "blog" })
	mk("f", "r6", 6, domain.Queued, func(x *domain.Task) { x.Event.Source = "other" })
	mk("g", "r7", 7, domain.Superseded, nil)
	mk("i", "r8", 8, domain.Queued, func(x *domain.Task) { x.Spec.Name = "nightly" })
	mk("j", "r9", 9, domain.Queued, func(x *domain.Task) { x.Repo.Host = "other.example" })
	create(t, s, person("h"))
	got, err := s.Store.LiveInGroup(context.Background(), shop, "review", "forge", "g")
	if err != nil || len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Errorf("live = %+v, %v, want b then a", got, err)
	}
}

func hasNewer(t *testing.T, s Subject) {
	mk := func(id domain.TaskID, rev domain.Revision, created int64, state domain.State, edit func(*domain.Task)) {
		task := evented(id, rev)
		task.CreatedAt, task.State = at(created), state
		if edit != nil {
			edit(&task)
		}
		create(t, s, task)
	}
	prompt := func(id domain.TaskID, created int64, by domain.Person, state domain.State, edit func(*domain.Task)) {
		task := person(id)
		task.CreatedAt, task.State, task.StartedBy = at(created), state, by
		if edit != nil {
			edit(&task)
		}
		create(t, s, task)
	}
	mk("a", "r1", 1, domain.Done, nil)
	mk("b", "r2", 2, domain.Queued, nil)
	mk("c", "r3", 3, domain.Queued, func(x *domain.Task) { x.Event.Group = "other" })
	mk("d", "r4", 4, domain.Running, func(x *domain.Task) { x.Spec.Name = "nightly" })
	mk("e", "r5", 5, domain.Running, func(x *domain.Task) { x.Repo.Path = "blog" })
	mk("f", "r6", 6, domain.Done, nil)
	mk("g", "r7", 7, domain.Cancelled, nil)
	prompt("h", 1, "ann", domain.Done, nil)
	prompt("i", 2, "bob", domain.Running, nil)
	prompt("j", 3, "ann", domain.Queued, nil)
	prompt("k", 4, "ann", domain.Running, func(x *domain.Task) { x.Repo.Path = "blog" })
	prompt("l", 5, "ann", domain.Failed, nil)
	prompt("m", 5, "ann", domain.Done, nil)
	want := map[domain.TaskID]bool{
		"a": true, "b": true, "c": false, "d": false, "e": false, "f": true, "g": false,
		"h": true, "i": false, "j": true, "k": false, "l": true, "m": false,
	}
	for id, newer := range want {
		got, err := s.Store.HasNewer(context.Background(), load(t, s, id))
		if err != nil || got != newer {
			t.Errorf("a newer task than %s = %v, %v, want %v", id, got, err, newer)
		}
	}
}

func copies(t *testing.T, s Subject) {
	create(t, s, full("t1"))
	got := load(t, s, "t1")
	got.Event.Context[0] = 'X'
	got.Spec.File = "changed"
	again := load(t, s, "t1")
	if again.Event.Context[0] != '{' || again.Spec.File != "specs/review.yaml" {
		t.Errorf("a caller changed the stored task: %+v", again)
	}
}

func tryNeedsArmRun(t *testing.T, s Subject) {
	ctx := context.Background()
	tried := evented("t1", "r1")
	tried.Event.Group = tried.Event.Group.ForTry("t1")
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: tried, Create: true, Events: eventsFrom("t1", 1, 1)}); err == nil {
		t.Error("a task whose group has a Try's ending and no arm run was stored")
	}
	if _, err := s.Store.Load(ctx, "t1"); err == nil {
		t.Error("a refused create left a task behind")
	}
	tried.ArmRun = "t1"
	cur := create(t, s, tried)
	cur.ArmRun = ""
	if _, err := s.Store.Save(ctx, domain.TaskWrite{Task: cur}); err == nil {
		t.Error("a Try's task lost its arm run")
	}
	if got := load(t, s, "t1").ArmRun; got != "t1" {
		t.Errorf("a refused write left the arm run %q, want t1", got)
	}
}

func armRun(t *testing.T, s Subject) {
	tried := evented("t1", "r1")
	tried.ArmRun = "t1"
	create(t, s, tried)
	create(t, s, evented("t2", "r2"))
	if got := load(t, s, "t1").ArmRun; got != "t1" {
		t.Errorf("a task a Try started came back with arm run %q, want its own id", got)
	}
	if got := load(t, s, "t2").ArmRun; got != "" {
		t.Errorf("a task no Try measures came back with arm run %q, want none", got)
	}
}
