package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestPrepareNowStartsATaskThePageLinksAndSaysWhyItsStateWasNotSaved(t *testing.T) {
	t.Parallel()
	r := newWarmRigWith(t, func(c *config) { c.prepareTasks = true }, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.buildNow("Mia").has(t, http.StatusOK, "Preparing on host-a.")
	row := r.shopRow()
	if !strings.Contains(row, "Preparing: an agent runs the setup command") || !strings.Contains(row, `href="/tasks/1"`) {
		t.Fatalf("the page does not show the Prepare task: %s", row)
	}
	r.buildNow("Ken").has(t, http.StatusOK, "Already preparing on host-a.")
	tasks, db := r.tasks()
	eventually(t, "the Prepare task running", func() bool {
		got, err := db.Load(t.Context(), "1")
		return err == nil && got.State == domain.Running && got.MaySave() && got.StartedBy == "Mia"
	})
	code, box := askBox(r.replica, "1")
	if code != http.StatusOK || !strings.Contains(box.SetupFailed, "runner is too old") {
		t.Fatalf("%d, %+v, want a runner with no warm.save to say so", code, box)
	}
	if row := r.shopRow(); !strings.Contains(row, "Failed just now: the state could not be saved") || !strings.Contains(row, `href="/tasks/1"`) {
		t.Errorf("the page after it: %s", row)
	}
	if _, err := tasks.Cancel(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	r.do(hx(req{method: http.MethodPost, path: "/api/tasks/1/retry", person: "Mia"})).has(t, http.StatusConflict, "Press Prepare now")
}
