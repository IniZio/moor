package runner

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

type lookHost struct {
	Host
	looked, listed []Held
	lists          int
}

func (h *lookHost) Lookup(context.Context, string) ([]Held, error) { return h.looked, nil }

func (h *lookHost) List(context.Context) ([]Held, error) {
	h.lists++
	return h.listed, nil
}

// A runner that restarted does not know yet which pod a task runs in, so its lookup finds nothing and the listing tells.
func TestATaskIsListedOnlyWhenItsLookupMissesIt(t *testing.T) {
	t7 := Held{Fence: wire.Fence{Task: "t7", Run: 1, Gen: 1}}
	h := &lookHost{looked: []Held{t7}}
	r := New(Config{Host: h})
	if _, ok, err := r.held(context.Background(), "t7"); err != nil || !ok || h.lists != 0 {
		t.Fatalf("found %v, %v after %d lists, want it from the lookup", ok, err, h.lists)
	}
	h.looked, h.listed = nil, []Held{t7}
	if _, ok, err := r.held(context.Background(), "t7"); err != nil || !ok || h.lists != 1 {
		t.Fatalf("found %v, %v after %d lists, want it from one list", ok, err, h.lists)
	}
}
