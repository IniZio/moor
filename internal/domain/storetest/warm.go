package storetest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// WarmStore is the calls the warm state logic makes. It mirrors the interface in package warm, which this package
// cannot import.
type WarmStore interface {
	// QueueWarm queues the build of a key for its repository on its machine and says whether it did. A key the pair
	// has a row of in any state is not queued again. A newer key replaces a queued one of the pair, never a building
	// one. A zero UsedAt takes the pair's last use, or the time its last task ran there, or the queue time when it has none.
	QueueWarm(ctx context.Context, w domain.WarmRow) (bool, error)
	// NextWarm gives the machine's building row, or else marks its oldest queued row building and gives that. ok is
	// false when it has neither.
	NextWarm(ctx context.Context, machine domain.RunnerID) (domain.WarmRow, bool, error)
	// ClaimWarm gives the queued row w names to w.Task as preparing, queued at w.QueuedAt, and says whether it did. It does
	// not while any state is under way on the machine.
	ClaimWarm(ctx context.Context, w domain.WarmRow) (bool, error)
	// EndWarm records a building row as ready, with its image, volume, commit and build time, or as failed with its
	// reason. A row that is not building is left as it is.
	EndWarm(ctx context.Context, w domain.WarmRow) error
	// MoveWarm records the row as given when it is still in phase from, and says whether it was.
	MoveWarm(ctx context.Context, from domain.WarmPhase, w domain.WarmRow) (bool, error)
	// WarmStates lists the pair's rows, the newest queued first.
	WarmStates(ctx context.Context, repo domain.Repo, machine domain.RunnerID) ([]domain.WarmRow, error)
	// WarmBuilds lists the rows that are building, on every machine.
	WarmBuilds(ctx context.Context) ([]domain.WarmRow, error)
	// UsedWarm records a task start of the repository on the machine on every row of the pair.
	UsedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, at time.Time) error
	// DropQueuedWarm removes the pair's queued rows and leaves the others.
	DropQueuedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID) error
	// WarmPlaces lists the pairs last used at or after since.
	WarmPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error)
	// AllWarm lists every row, by repository, machine, then the newest queued first.
	AllWarm(ctx context.Context) ([]domain.WarmRow, error)
	// MachineWarm lists the machine's rows of every repository, by repository, then the newest queued first.
	MachineWarm(ctx context.Context, machine domain.RunnerID) ([]domain.WarmRow, error)
	// DropWarm removes the pair's rows of the keys in any state but building, and leaves the rest.
	DropWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, keys []string) error
}

// RunWarm runs every warm state case on a fresh store.
func RunWarm(t *testing.T, fresh func(t *testing.T) WarmStore) {
	t.Helper()
	cases := []struct {
		name string
		run  func(*testing.T, WarmStore)
	}{
		{"one build at a time per machine, oldest first", warmOneAtATime},
		{"a newer key replaces a queued build of the pair", warmReplaces},
		{"a key the pair has is not queued again", warmOnce},
		{"a build ends ready or failed, once", warmEnds},
		{"a start is recorded on every row of the pair", warmUsed},
		{"dropping the queued rows of a pair leaves the rest", warmDropQueued},
		{"a machine lists its rows of every repository", warmMachineRows},
		{"dropping rows by key leaves the building ones and the other keys", warmDropKeys},
		{"a build keeps its output, size and times, ready or failed", warmKeepsLog},
		{"a rebuild queues beside its ready key and the plain key it extends is not queued again", warmRebuilds},
		{"one Prepare task's state at a time per pair, which moves only from the phase it is in", warmPrepares},
		{"a row keeps its Box image, and queueing its key again fills one it lacks", warmBox},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t, fresh(t))
		})
	}
}

var api = domain.Repo{Host: "forge.example", Path: "acme/api"}

func queued(repo domain.Repo, m domain.RunnerID, key string, n int64) domain.WarmRow {
	return domain.WarmRow{Repo: repo, Machine: m, Key: key, Phase: domain.WarmQueued, Branch: "main", Commit: "c-" + domain.Commit(key), HomeCommit: "h1", QueuedAt: at(n)}
}

func queue(t *testing.T, s WarmStore, w domain.WarmRow, want bool) {
	t.Helper()
	if got, err := s.QueueWarm(context.Background(), w); err != nil || got != want {
		t.Fatalf("queue %s on %s: %v, %v, want %v", w.Key, w.Machine, got, err, want)
	}
}

func next(t *testing.T, s WarmStore, m domain.RunnerID) (domain.WarmRow, bool) {
	t.Helper()
	w, ok, err := s.NextWarm(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	return w, ok
}

func keys(t *testing.T, s WarmStore, repo domain.Repo, m domain.RunnerID) []string {
	t.Helper()
	rows, err := s.WarmStates(context.Background(), repo, m)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Key+":"+string(r.Phase))
	}
	return out
}

func warmOneAtATime(t *testing.T, s WarmStore) {
	if _, ok := next(t, s, "m1"); ok {
		t.Fatal("an empty store gave a build")
	}
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	queue(t, s, queued(api, "m1", "k2", 2), true)
	queue(t, s, queued(api, "m2", "k3", 3), true)
	w, ok := next(t, s, "m1")
	if !ok || w.Key != "k1" || w.Phase != domain.WarmBuilding || w.Commit != "c-k1" || w.HomeCommit != "h1" || w.Branch != "main" || !w.QueuedAt.Equal(at(1)) {
		t.Fatalf("first build = %+v, %v", w, ok)
	}
	if again, _ := next(t, s, "m1"); again.Key != "k1" {
		t.Errorf("while k1 builds the machine got %s", again.Key)
	}
	if other, _ := next(t, s, "m2"); other.Key != "k3" {
		t.Errorf("the other machine got %s", other.Key)
	}
	builds, err := s.WarmBuilds(context.Background())
	if err != nil || len(builds) != 2 {
		t.Errorf("building rows %+v, %v", builds, err)
	}
	ready := w
	ready.Phase, ready.Image, ready.Volume, ready.BuiltAt = domain.WarmReady, "img", "vol", at(10)
	must(t, s.EndWarm(context.Background(), ready))
	if w, _ := next(t, s, "m1"); w.Key != "k2" {
		t.Errorf("after k1 the machine got %s", w.Key)
	}
}

func warmReplaces(t *testing.T, s WarmStore) {
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	next(t, s, "m1")
	queue(t, s, queued(shop, "m1", "k2", 2), true)
	queue(t, s, queued(shop, "m1", "k3", 3), true)
	queue(t, s, queued(shop, "m2", "k2", 4), true)
	queue(t, s, queued(api, "m1", "k9", 5), true)
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{"k3:queued", "k1:building"}) {
		t.Errorf("shop on m1 = %v", got)
	}
	if got := keys(t, s, shop, "m2"); !slices.Equal(got, []string{"k2:queued"}) {
		t.Errorf("shop on m2 = %v", got)
	}
	if got := keys(t, s, api, "m1"); !slices.Equal(got, []string{"k9:queued"}) {
		t.Errorf("api on m1 = %v", got)
	}
}

func warmBox(t *testing.T, s WarmStore) {
	ctx := context.Background()
	named := queued(shop, "m2", "k2", 1)
	named.Box, named.Dir = "sha256:b2", "shop-web"
	queue(t, s, named, true)
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	w, _ := next(t, s, "m1")
	w.Phase, w.Image, w.BuiltAt = domain.WarmReady, "moor-warm:k1", at(2)
	must(t, s.EndWarm(ctx, w))
	again := queued(shop, "m1", "k1", 3)
	again.Box = "sha256:b1"
	queue(t, s, again, false)
	again.Box = "sha256:other"
	queue(t, s, again, false)
	for m, want := range map[domain.RunnerID]string{"m1": "sha256:b1", "m2": "sha256:b2"} {
		rows, err := s.WarmStates(ctx, shop, m)
		if err != nil || len(rows) != 1 || rows[0].Box != want || rows[0].Dir != map[domain.RunnerID]string{"m2": "shop-web"}[m] {
			t.Errorf("%s rows %+v, %v, want Box %s", m, rows, err, want)
		}
	}
}

func warmOnce(t *testing.T, s WarmStore) {
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	queue(t, s, queued(shop, "m1", "k1", 2), false)
	w, _ := next(t, s, "m1")
	queue(t, s, queued(shop, "m1", "k1", 3), false)
	w.Phase, w.Failure = domain.WarmFailed, "setup failed"
	must(t, s.EndWarm(context.Background(), w))
	queue(t, s, queued(shop, "m1", "k1", 4), false)
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{"k1:failed"}) {
		t.Errorf("rows = %v", got)
	}
}

func warmEnds(t *testing.T, s WarmStore) {
	ctx := context.Background()
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	queue(t, s, queued(shop, "m2", "k2", 2), true)
	w, _ := next(t, s, "m1")
	w.Phase, w.Image, w.Volume, w.Commit, w.BuiltAt = domain.WarmReady, "moor-warm:ab", "moor-warm-ab", "c-built", at(20)
	must(t, s.EndWarm(ctx, w))
	late := w
	late.Phase, late.Failure = domain.WarmFailed, "late"
	must(t, s.EndWarm(ctx, late))
	rows, err := s.WarmStates(ctx, shop, "m1")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	if r := rows[0]; r.Phase != domain.WarmReady || r.Image != "moor-warm:ab" || r.Volume != "moor-warm-ab" || r.Commit != "c-built" || !r.BuiltAt.Equal(at(20)) || r.Failure != "" {
		t.Errorf("ready row = %+v", r)
	}
	queuedOnly := queued(shop, "m2", "k2", 2)
	queuedOnly.Phase, queuedOnly.Failure = domain.WarmFailed, "never built"
	must(t, s.EndWarm(ctx, queuedOnly))
	if got := keys(t, s, shop, "m2"); !slices.Equal(got, []string{"k2:queued"}) {
		t.Errorf("a queued row was ended: %v", got)
	}
	f, _ := next(t, s, "m2")
	f.Phase, f.Failure = domain.WarmFailed, "make: *** [setup] Error 2"
	must(t, s.EndWarm(ctx, f))
	rows, _ = s.WarmStates(ctx, shop, "m2")
	if len(rows) != 1 || rows[0].Phase != domain.WarmFailed || rows[0].Failure != "make: *** [setup] Error 2" || rows[0].Image != "" {
		t.Errorf("failed row = %+v", rows)
	}
}

func warmUsed(t *testing.T, s WarmStore) {
	ctx := context.Background()
	first := queued(shop, "m1", "k1", 1)
	first.UsedAt = at(1)
	queue(t, s, first, true)
	next(t, s, "m1")
	must(t, s.UsedWarm(ctx, shop, "m1", at(50)))
	queue(t, s, queued(shop, "m1", "k2", 60), true)
	queue(t, s, queued(api, "m2", "k3", 70), true)
	rows, err := s.WarmStates(ctx, shop, "m1")
	if err != nil || len(rows) != 2 || !rows[0].UsedAt.Equal(at(50)) || !rows[1].UsedAt.Equal(at(50)) {
		t.Fatalf("rows %+v, %v", rows, err)
	}
	if rows, _ := s.WarmStates(ctx, api, "m2"); len(rows) != 1 || !rows[0].UsedAt.Equal(at(70)) {
		t.Errorf("a pair never used took %+v", rows)
	}
	places, err := s.WarmPlaces(ctx, at(55))
	if err != nil || !slices.Equal(places, []domain.WarmPlace{{Repo: api, Machine: "m2"}}) {
		t.Errorf("places since 55 = %+v, %v", places, err)
	}
	places, _ = s.WarmPlaces(ctx, at(50))
	if len(places) != 2 {
		t.Errorf("places since 50 = %+v", places)
	}
}

func warmMachineRows(t *testing.T, s WarmStore) {
	ctx := context.Background()
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	queue(t, s, queued(api, "m1", "k2", 2), true)
	queue(t, s, queued(api, "m2", "k3", 3), true)
	rows, err := s.MachineWarm(ctx, "m1")
	if err != nil || len(rows) != 2 || rows[0].Key != "k2" || rows[1].Key != "k1" || rows[0].Machine != "m1" {
		t.Errorf("m1 rows %+v, %v, want api's k2 then shop's k1", rows, err)
	}
	if rows, err := s.MachineWarm(ctx, "m9"); err != nil || len(rows) != 0 {
		t.Errorf("a machine with none: %+v, %v", rows, err)
	}
}

func warmDropKeys(t *testing.T, s WarmStore) {
	ctx := context.Background()
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	w, _ := next(t, s, "m1")
	w.Phase, w.Image, w.Volume, w.BuiltAt = domain.WarmReady, "img", "vol", at(2)
	must(t, s.EndWarm(ctx, w))
	queue(t, s, queued(shop, "m1", "k2", 3), true)
	w, _ = next(t, s, "m1")
	queue(t, s, queued(shop, "m1", "k3", 4), true)
	queue(t, s, queued(shop, "m2", "k1", 5), true)
	queue(t, s, queued(api, "m1", "k1", 6), true)
	must(t, s.DropWarm(ctx, shop, "m1", []string{"k1", "k2", "k3", "k9"}))
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{"k2:building"}) {
		t.Errorf("shop on m1 = %v, want only the building row", got)
	}
	if got := keys(t, s, shop, "m2"); !slices.Equal(got, []string{"k1:queued"}) {
		t.Errorf("shop on m2 = %v", got)
	}
	if got := keys(t, s, api, "m1"); !slices.Equal(got, []string{"k1:queued"}) {
		t.Errorf("api on m1 = %v", got)
	}
	must(t, s.DropWarm(ctx, shop, "m1", nil))
}

func warmDropQueued(t *testing.T, s WarmStore) {
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	next(t, s, "m1")
	queue(t, s, queued(shop, "m1", "k2", 2), true)
	queue(t, s, queued(shop, "m2", "k3", 3), true)
	must(t, s.DropQueuedWarm(context.Background(), shop, "m1"))
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{"k1:building"}) {
		t.Errorf("shop on m1 = %v", got)
	}
	if got := keys(t, s, shop, "m2"); !slices.Equal(got, []string{"k3:queued"}) {
		t.Errorf("shop on m2 = %v", got)
	}
}

func warmKeepsLog(t *testing.T, s WarmStore) {
	ctx := context.Background()
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	queue(t, s, queued(api, "m1", "k2", 2), true)
	w, _ := next(t, s, "m1")
	if w.StartedAt.IsZero() || !w.EndedAt.IsZero() {
		t.Errorf("a building row has started %v and ended %v, want started only", w.StartedAt, w.EndedAt)
	}
	w.Phase, w.Image, w.Volume, w.BuiltAt, w.Output, w.ImageBytes = domain.WarmReady, "img", "vol", at(20), "line 1\nline 2", 1<<30
	must(t, s.EndWarm(ctx, w))
	if again, _ := next(t, s, "m1"); again.Key != "k2" {
		t.Fatalf("after the first ended the machine got %s", again.Key)
	}
	w2, _ := next(t, s, "m1")
	w2.Phase, w2.Failure, w2.Output, w2.EndedAt = domain.WarmFailed, "make: Error 2", "oops\nmake: Error 2", at(30)
	must(t, s.EndWarm(ctx, w2))
	all, err := s.AllWarm(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("all rows %+v, %v", all, err)
	}
	got := map[string]domain.WarmRow{all[0].Key: all[0], all[1].Key: all[1]}
	if r := got["k1"]; r.Output != "line 1\nline 2" || r.ImageBytes != 1<<30 || r.StartedAt.IsZero() || r.EndedAt.IsZero() || r.EndedAt.Before(r.StartedAt) {
		t.Errorf("ready row = %+v", r)
	}
	if r := got["k2"]; r.Output != "oops\nmake: Error 2" || r.Failure != "make: Error 2" || r.ImageBytes != 0 || r.StartedAt.IsZero() || !r.EndedAt.Equal(at(30)) {
		t.Errorf("failed row = %+v", r)
	}
}

func warmPrepares(t *testing.T, s WarmStore) {
	ctx := context.Background()
	claim := func(repo domain.Repo, key string, n int64) domain.WarmRow {
		w := queued(repo, "m1", key, n)
		w.Phase, w.Task = domain.WarmPreparing, domain.TaskID("t"+key)
		return w
	}
	queue(t, s, queued(shop, "m1", "k0", 1), true)
	first := claim(shop, "k1", 2)
	queue(t, s, first, true)
	queue(t, s, claim(shop, "k2", 3), false)
	queue(t, s, claim(api, "k2", 4), true)
	warmClaims(t, s)
	if w, ok := next(t, s, "m1"); ok {
		t.Errorf("a machine was given %+v to build", w)
	}
	move := func(from, to domain.WarmPhase, want bool) {
		t.Helper()
		first.Phase = to
		if got, err := s.MoveWarm(ctx, from, first); err != nil || got != want {
			t.Fatalf("move %s to %s: %v, %v, want %v", from, to, got, err, want)
		}
	}
	move(domain.WarmPreparing, domain.WarmSaving, true)
	move(domain.WarmPreparing, domain.WarmSaving, false)
	first.Image, first.Volume, first.BuiltAt = "img", "vol", at(9)
	move(domain.WarmSaving, domain.WarmChecking, true)
	must(t, s.DropWarm(ctx, shop, "m1", []string{"k1"}))
	rows, err := s.WarmStates(ctx, shop, "m1")
	if err != nil || len(rows) != 1 || rows[0].Task != "tk1" || rows[0].Image != "img" || !rows[0].BuiltAt.Equal(at(9)) || !rows[0].EndedAt.IsZero() {
		t.Fatalf("rows %+v, %v, want the one being checked", rows, err)
	}
	move(domain.WarmChecking, domain.WarmReady, true)
	queue(t, s, claim(shop, "k2", 5), true)
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{"k2:preparing", "k1:ready"}) {
		t.Errorf("rows = %v", got)
	}
}

func warmClaims(t *testing.T, s WarmStore) {
	t.Helper()
	claim := func(repo domain.Repo, key string, want bool) {
		t.Helper()
		w := queued(repo, "m3", key, 20)
		w.Task = domain.TaskID("t" + key)
		if got, err := s.ClaimWarm(context.Background(), w); err != nil || got != want {
			t.Fatalf("claim %s: %v, %v, want %v", key, got, err, want)
		}
	}
	queue(t, s, queued(shop, "m3", "c1", 1), true)
	queue(t, s, queued(api, "m3", "c2", 2), true)
	claim(shop, "c9", false)
	claim(shop, "c1", true)
	claim(api, "c2", false)
	rows, err := s.MachineWarm(context.Background(), "m3")
	if err != nil || len(rows) != 2 || rows[0].Phase != domain.WarmQueued || rows[1].Phase != domain.WarmPreparing || rows[1].Task != "tc1" || !rows[1].QueuedAt.Equal(at(20)) {
		t.Fatalf("rows %+v, %v, want c1 claimed and c2 still queued", rows, err)
	}
	done := rows[1]
	done.Phase, done.Failure = domain.WarmFailed, "boom"
	if moved, err := s.MoveWarm(context.Background(), domain.WarmPreparing, done); err != nil || !moved {
		t.Fatalf("end c1: %v, %v", moved, err)
	}
	claim(api, "c2", true)
}

func warmRebuilds(t *testing.T, s WarmStore) {
	ctx := context.Background()
	queue(t, s, queued(shop, "m1", "k1", 1), true)
	w, _ := next(t, s, "m1")
	w.Phase, w.Image, w.Volume, w.BuiltAt = domain.WarmReady, "img", "vol", at(5)
	must(t, s.EndWarm(ctx, w))
	queue(t, s, queued(shop, "m1", "k1", 6), false)
	again := domain.RebuildKey("k1", at(7))
	queue(t, s, queued(shop, "m1", again, 7), true)
	queue(t, s, queued(shop, "m1", again, 8), false)
	queue(t, s, queued(shop, "m1", "k1", 9), false)
	if got := keys(t, s, shop, "m1"); !slices.Equal(got, []string{again + ":queued", "k1:ready"}) {
		t.Errorf("rows = %v", got)
	}
	queue(t, s, queued(shop, "m1", domain.RebuildKey("k1", at(70)), 70), true)
	if got := keys(t, s, shop, "m1"); len(got) != 2 || got[1] != "k1:ready" {
		t.Errorf("a newer rebuild must replace the queued one and leave the ready key: %v", got)
	}
	all, err := s.AllWarm(ctx)
	if err != nil || len(all) != 2 {
		t.Errorf("all rows %+v, %v", all, err)
	}
}
