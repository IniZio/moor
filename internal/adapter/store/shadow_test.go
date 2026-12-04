package store

import (
	"context"
	"errors"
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
	if err := s.SaveShadow(ctx, "1", domain.ShadowSaved{Made: first}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveShadow(ctx, "1", domain.ShadowSaved{Made: newest, Bundle: []byte("objects")}); err != nil {
		t.Fatal(err)
	}
	if got, err := openStore(t, dsn).ShadowMade(ctx, "1"); err != nil || !reflect.DeepEqual(got, newest) {
		t.Errorf("read back %+v %v, want the newest save %+v", got, err, newest)
	}
	if got, err := s.ShadowSaved(ctx, "1"); err != nil || string(got.Bundle) != "objects" {
		t.Errorf("read back bundle %q %v, want the newest save's", got.Bundle, err)
	}
	wantNoShadow(t, s, "2")
}

// A save that lacks a branch, a pull request, or a comment or review of one, that the kept row has, as a proxy
// recreated with an empty shadow would send, is refused and the row stays as it was.
func TestASaveOfTheShadowNeverShrinksTheRow(t *testing.T) {
	s, ctx := openStore(t, schemaDSN(t)), context.Background()
	createTask(t, s, "1")
	pull := domain.ShadowPull{Number: 91, Title: "Bump lodash", Head: "deps/lodash", Base: "main", Comments: []domain.ShadowNote{{ID: 1, Body: "Looks right"}}}
	kept := domain.ShadowSaved{Made: domain.ShadowMade{Branches: []domain.ShadowBranch{{Name: "deps/lodash", SHA: "abc"}}, Pulls: []domain.ShadowPull{pull}}, Bundle: []byte("objects")}
	if err := s.SaveShadow(ctx, "1", kept); err != nil {
		t.Fatal(err)
	}
	noComment := pull
	noComment.Comments = nil
	for name, less := range map[string]domain.ShadowMade{
		"nothing":           {},
		"no branch":         {Pulls: kept.Made.Pulls},
		"no pull request":   {Branches: kept.Made.Branches},
		"no comment on one": {Branches: kept.Made.Branches, Pulls: []domain.ShadowPull{noComment}},
	} {
		if err := s.SaveShadow(ctx, "1", domain.ShadowSaved{Made: less}); !errors.Is(err, domain.ErrShadowShrinks) {
			t.Errorf("a save of %s: %v, want it refused", name, err)
		}
	}
	if got, err := s.ShadowSaved(ctx, "1"); err != nil || !reflect.DeepEqual(got, kept) {
		t.Errorf("the row is %+v %v, want the kept save %+v", got, err, kept)
	}
	more := kept
	more.Made.Branches = append(more.Made.Branches, domain.ShadowBranch{Name: "deps/react", SHA: "def"})
	if err := s.SaveShadow(ctx, "1", more); err != nil {
		t.Errorf("a save with one more branch: %v", err)
	}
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
