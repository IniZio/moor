package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// What a measured task made on its shadow is kept per task, the newest save in place of the last, and a fresh store
// on the same database reads it back.
func TestAShadowsMadeStateIsKeptPerTaskAndTheNewestWins(t *testing.T) {
	dsn := schemaDSN(t)
	s, ctx := openStore(t, dsn), context.Background()
	for _, id := range []string{"1", "2"} {
		createTask(t, s, id)
	}
	wantNoShadow(t, s, "1")
	first := domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "deps/lodash", Subjects: []string{"Bump lodash"}}}}
	newest := domain.ShadowMade{Branches: first.Branches, Pulls: []domain.ShadowPull{{
		Number: 91, Title: "Bump lodash", Head: "deps/lodash", Base: "main", Body: "Fixes CVE-2021-23337.", Diff: "+++ b/package.json\n",
		Comments: []domain.ShadowNote{{Body: "Looks right"}}, Reviews: []domain.ShadowNote{{Body: "Ship it", State: "APPROVED"}},
	}}}
	if err := s.SaveShadowMade(ctx, "1", first); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveShadowMade(ctx, "1", newest); err != nil {
		t.Fatal(err)
	}
	if got, err := openStore(t, dsn).ShadowMade(ctx, "1"); err != nil || !reflect.DeepEqual(got, newest) {
		t.Errorf("read back %+v %v, want the newest save %+v", got, err, newest)
	}
	wantNoShadow(t, s, "2")
}

func createTask(t *testing.T, s *Store, id string) {
	t.Helper()
	w := domain.TaskWrite{Task: newTask(id, "r"+domain.Revision(id)), Create: true, Events: []domain.EventRow{{Task: domain.TaskID(id), Seq: 1, At: time.Unix(1, 0), Kind: domain.KindNote}}}
	if _, err := s.Save(context.Background(), w); err != nil {
		t.Fatal(err)
	}
}

func wantNoShadow(t *testing.T, s *Store, id domain.TaskID) {
	t.Helper()
	if m, err := s.ShadowMade(context.Background(), id); err != nil || !m.Empty() {
		t.Errorf("task %s reads %+v %v, want nothing", id, m, err)
	}
}
