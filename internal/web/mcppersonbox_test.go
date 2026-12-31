package web

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestBoxListHoldsWhatTheBoxesApiHoldsForEachCaller(t *testing.T) {
	g := newPersonRig()
	k := &heldKeeper{boxes: []domain.Box{
		{ID: 1, Key: "box-1", Owner: "github.com/mia", Name: "api", Host: "m1", State: domain.HeldBoxRunning},
		{ID: 2, Key: "box-2", Owner: "github.com/ben", Name: "docs", Host: "m1", State: domain.HeldBoxAsleep},
	}}
	task := domain.BoxedTask{Task: domain.Task{ID: "11", Repo: shopWeb, Prompt: "Fix the cart", StartedBy: "github.com/mia", State: domain.Running, Runner: "m1"},
		Rows: []domain.EventRow{boxRowOf(1, "", domain.BoxReady)}}
	srv := g.toolPortal(t, func(_ *Config, d *Deps) { d.HeldBoxes, d.BoxList = k, boxesOf{task} })
	for _, who := range []string{"mia", "ben"} {
		code, page := status(t, "GET", srv.URL, who+".session", "/api/boxes", "")
		text, isErr := asPerson(t, srv, who+".session", "box_list", map[string]any{})
		if code != 200 || isErr {
			t.Fatalf("%s: page %d, tool error %v: %s", who, code, isErr, text)
		}
		var want, got struct{ Boxes []jsonBox }
		if json.Unmarshal([]byte(page), &want) != nil || json.Unmarshal([]byte(text), &got) != nil {
			t.Fatalf("%s: page %q, tool %q", who, page, text)
		}
		if len(want.Boxes) < 2 || !equalBoxes(got.Boxes, want.Boxes) {
			t.Errorf("%s: box_list %+v, page %+v", who, got.Boxes, want.Boxes)
		}
	}
}

func equalBoxes(a, b []jsonBox) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
