package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/domain/storetest"
)

func TestPostgresPassesTheBoxContract(t *testing.T) {
	t.Parallel()
	storetest.RunBoxes(t, func(t *testing.T) storetest.BoxStore { return freshStore(t) })
}

func TestRewritingAPersonCarriesTheirBoxes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	b, err := s.MakeBox(ctx, domain.Box{Owner: "kai", Name: "api", State: domain.HeldBoxCreating, CreatedAt: at, ChangedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	counts, err := s.RewritePeople(ctx, func(p domain.Person) (domain.Person, error) {
		if p == "kai" {
			return "kai@example.com", nil
		}
		return p, nil
	})
	if err != nil || counts["boxes.owner"] != 1 {
		t.Fatalf("rewrite %v, %v", counts, err)
	}
	got, err := s.BoxNamed(ctx, "kai@example.com", "api")
	if err != nil || got.Key != b.Key {
		t.Fatalf("kai@example.com's Box api %+v, %v, want %s", got, err, b.Key)
	}
}

func TestARoomKeepsItsHeldBoxesAndAnOldRowReadsNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	gen := linkedMachine(t, s, "m1")
	want := domain.Room{Slots: 2, Free: 0, Taken: 2, Holders: []domain.TaskID{"t1"}, Boxes: []domain.BoxHolder{{Key: "box-3", Name: "api", Owner: "kai"}}}
	if ok, err := s.NoteRoom(ctx, "m1", gen, &want); err != nil || !ok {
		t.Fatalf("NoteRoom = %v, %v", ok, err)
	}
	if got := roomOn(t, s, "m1"); got == nil || !reflect.DeepEqual(*got, want) {
		t.Errorf("the row gives back %+v, want %+v", got, want)
	}
	old := `{"slots":2,"free":1,"taken":1,"holders":["t1"],"wake":null,"updating":false,"draining":false,"proto":9,"typed":true}`
	if _, err := s.db.Exec(ctx, "UPDATE machines SET room = $2 WHERE id = $1", "m1", []byte(old)); err != nil {
		t.Fatal(err)
	}
	if got := roomOn(t, s, "m1"); got == nil || got.Boxes != nil || got.Free != 1 {
		t.Errorf("a row an older portal wrote reads %+v, want no held Boxes", got)
	}
}
