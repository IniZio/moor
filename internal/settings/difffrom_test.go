package settings_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestDiffFromShowsEveryLineOfTheTextAgainstTheVersionItIsOver(t *testing.T) {
	f := newFixture(reversingSealer{})
	f.save(t, 0, "a\nb\nc\nd\ne\n")
	f.save(t, 1, "a\nb\nc\nd\nf\n")
	got, err := f.svc.DiffFrom(context.Background(), 1, "a\nb\nc\nd\ng\n")
	want := []domain.DiffLine{
		{Kind: domain.DiffSame, Text: "a"},
		{Kind: domain.DiffSame, Text: "b"},
		{Kind: domain.DiffSame, Text: "c"},
		{Kind: domain.DiffSame, Text: "d"},
		{Kind: domain.DiffRemoved, Text: "e"},
		{Kind: domain.DiffAdded, Text: "g"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("diff = %+v, %v, want %+v over v1, not the newest", got, err, want)
	}
	if _, err := f.svc.DiffFrom(context.Background(), 9, "x\n"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("diff over a version never saved: %v, want not found", err)
	}
}
