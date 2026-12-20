package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// prepareFailedRig is a portal whose Prepare of shop-web has failed on its one machine, as it does when the runner
// cannot save the state, and the Prepare task that failed, which Mia started and cancelled, is task 1.
func prepareFailedRig(t *testing.T) *warmRig {
	t.Helper()
	r := newWarmRigWith(t, func(c *config) { c.prepareTasks = true }, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.buildNow("Mia").has(t, http.StatusOK, "Preparing on host-a.")
	_, db := r.tasks()
	eventually(t, "the Prepare task running", func() bool {
		got, err := db.Load(t.Context(), "1")
		return err == nil && got.State == domain.Running
	})
	if code, box := askBox(r.replica, "1"); code != http.StatusOK || !strings.Contains(box.SetupFailed, "runner is too old") {
		t.Fatalf("%d, %+v, want a runner with no warm.save to say so", code, box)
	}
	eventually(t, "the failed state", func() bool {
		return strings.Contains(r.shopRow(), `>Failed</span><span class="mo-st-box-line mo-st-why">: the state could not be saved`)
	})
	tasks, db := r.tasks()
	if _, err := tasks.Cancel(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the Prepare task over", func() bool {
		got, err := db.Load(t.Context(), "1")
		return err == nil && !got.State.Live()
	})
	time.Sleep(1100 * time.Millisecond) // a rebuild's key names the second it was queued in
	return r
}

func TestAFailedPrepareWaitsInTheInboxOfEveryoneWhoCanPrepareNowAndRetryPreparesAgain(t *testing.T) {
	t.Parallel()
	r := prepareFailedRig(t)

	ken := r.do(get("Ken", "/inbox"))
	ken.has(t, http.StatusOK, "Prepare failed", "shop-web", `mo-dl-what">the state could not be saved`, waiting(1), `id="inbox-n">1<`)
	detail := r.do(get("Ken", "/inbox?item=prepare-1"))
	detail.has(t, http.StatusOK, "Prepare failed on example-org/shop-web", "the state could not be saved", "You can push to example-org/shop-web",
		`hx-post="/inbox/tasks/1/prepare"`, ">Retry</button>", `href="/tasks/1"`)
	detail.lacks(t, "Mark done", "forge", "team")
	r.do(get("Mia", "/inbox")).has(t, http.StatusOK, "Prepare failed", waiting(1))

	r.m.host.mu.Lock()
	r.m.host.saves = true
	r.m.host.mu.Unlock()
	retry := r.do(hx(req{method: http.MethodPost, path: "/inbox/tasks/1/prepare", person: "Ken"}))
	retry.has(t, http.StatusOK, "Preparing on host-a.", `id="n-waiting" hx-swap-oob="true">0<`)
	r.do(get("Ken", "/inbox")).has(t, http.StatusOK, waiting(0))

	_, db := r.tasks()
	eventually(t, "the second Prepare task running", func() bool {
		got, err := db.Load(t.Context(), "2")
		return err == nil && got.State == domain.Running
	})
	if code, box := askBox(r.replica, "2"); code != http.StatusOK || box.SetupFailed != "" || box.StateFailed != "" {
		t.Fatalf("%d, %+v", code, box)
	}
	eventually(t, "the state ready", func() bool { return strings.Contains(r.shopRow(), `data-kind="done"`) })
	ken = r.do(get("Ken", "/inbox"))
	ken.has(t, http.StatusOK, waiting(0))
	ken.lacks(t, "Prepare failed")
}

func TestRetryOfAFailedPrepareAnswersAnUnknownTaskASignedOutPersonAndAPrepareUnderWayInPlainWords(t *testing.T) {
	t.Parallel()
	r := prepareFailedRig(t)
	r.do(hx(req{method: http.MethodPost, path: "/inbox/tasks/99/prepare", person: "Ken"})).has(t, http.StatusNotFound)
	r.do(req{method: http.MethodPost, path: "/inbox/tasks/1/prepare"}).has(t, http.StatusUnauthorized)
	r.do(hx(req{method: http.MethodPost, path: "/inbox/tasks/1/prepare", person: "Ken"})).has(t, http.StatusOK, "Preparing on host-a.")
	r.do(hx(req{method: http.MethodPost, path: "/inbox/tasks/1/prepare", person: "Ken"})).has(t, http.StatusOK, "Already preparing on host-a.")
}
