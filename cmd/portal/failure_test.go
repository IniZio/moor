package main

import (
	"context"
	"html"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// fails takes a seeded task of Mia's to failed with reason, from the running state or from the start.
func (a *app) fails(id, from, reason string) {
	a.t.Helper()
	if from == "running" {
		a.seedRun(id)
	} else {
		a.seed(seeded(id, 0, domain.Queued, "Mia"))
		a.play(id,
			stateRow(t0, "", "queued", "started by Mia"),
			stateRow(t0.Add(6*time.Second), "queued", "starting", "slot taken on build-1"))
	}
	end := t0.Add(3 * time.Minute)
	a.play(id, stateRow(end, from, "failed", reason))
	db := a.store()
	failed, err := db.Load(context.Background(), domain.TaskID(id))
	if err != nil {
		a.t.Fatal(err)
	}
	failed.Failure, failed.EndedAt = reason, end
	if _, err := db.Save(context.Background(), domain.TaskWrite{Task: failed}); err != nil {
		a.t.Fatal(err)
	}
}

func TestAFailedTaskLeadsWithAPlainLineANextStepAndFoldsTheRawReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, from, reason, line, next string
	}{
		{"no machine", "running", "machine revoked", "The machine running this task went away.", "A new run starts on a machine that is online."},
		{"no machine left the containers", "running", "the task containers are gone from its machine", "The machine running this task went away.", "A new run starts on a machine that is online."},
		{"checkout", "starting", "check out github.com/example-org/shop-web: fatal: repository not found", "The Box could not check out the repository.", "Check that the repository still exists and the app can read it, then re-run it."},
		{"setup", "starting", "setup failed: make: *** [setup] Error 2", "The Box did not finish its setup.", "Fix the setup command, then re-run it."},
		{"out of memory", "running", "Box container exited with code 137 (OOMKilled, limit 8 GiB)", "The Box ran out of memory.", "Re-run it with a smaller task, such as one page at a time."},
		{"credential", "running", "git push: remote: Bad credentials", "A connection was refused.", "Check the connection in Settings, then re-run it."},
		{"credential on checkout", "starting", "check out github.com/example-org/shop-web: fatal: The requested URL returned error: 403", "A connection was refused.", "Check the connection in Settings, then re-run it."},
		{"time limit", "running", "time limit reached", "The task ran out of time.", "Re-run it with a smaller task, or split the work in two."},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newApp(t).withRepos()
			id := string(rune('1' + i))
			a.fails(id, c.from, c.reason)
			r := a.do(get("Mia", "/tasks/"+id))
			raw := html.EscapeString(c.reason)
			r.has(t, http.StatusOK, c.line, c.next, `<details id="fail-reason"`, "Reason from the", raw)
			r.lacks(t, "send a message", "sandbox", "Send a message")
			at := func(s string) int { return strings.Index(r.body, s) }
			fold := at(`<details id="fail-reason"`)
			if at(c.line) >= at(c.next) || at(c.next) >= fold || fold >= at(raw) {
				t.Errorf("want the line, the next step, then the folded reason, got %d %d %d %d", at(c.line), at(c.next), fold, at(raw))
			}
			if strings.Contains(r.body, `<details id="fail-reason" open`) {
				t.Error("the raw reason opens by default")
			}
		})
	}
}

func TestAFailedTaskNoClassFitsKeepsItsPartNameAndFoldsTheReason(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.fails("1", "running", "the agent exited with code 1")
	a.fails("2", "starting", "the Box image was not found")
	agent := a.do(get("Mia", "/tasks/1"))
	agent.has(t, http.StatusOK, "Agent failed.", "View in Activity", "Re-run it. The reason is folded below.", "Reason from the Agent part", `<details id="fail-reason"`, "the agent exited with code 1")
	setup := a.do(get("Mia", "/tasks/2"))
	setup.has(t, http.StatusOK, "Set up failed.", "View in Activity", "Reason from the Set up part", "the Box image was not found")
	agent.lacks(t, "send a message", "sandbox")
	setup.lacks(t, "send a message", "sandbox")
}
