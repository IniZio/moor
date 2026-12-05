package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const launcherTest = "experiments:\n  launcher:\n    field: harness\n    arms: {claude: 1, grok: 1}\n"

func TestAnExperimentSplitsRunsByArmAndItsCompareGroupsThemByTheLock(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, launcherTest)
	mia := r.as(homeWriter)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	arms := map[string]int{}
	for range 8 {
		arms[r.runInExperiment(mia, h).Harness]++
	}
	if arms["claude"] == 0 || arms["grok"] == 0 {
		t.Fatalf("eight runs took arms %v, want both", arms)
	}
	before := r.ids()
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"main"}`}).has(t, http.StatusCreated)
	for _, id := range newIDs(before, r.ids()) {
		if tk := h.load(id); tk.Experiments != nil || tk.Harness != domain.DefaultHarness {
			t.Errorf("a Try's task joined the experiment: %q %v", tk.Harness, tk.Experiments)
		}
	}
	compareArms(t, mia, arms)
	mia.call(get("", "/api/experiments/nothing")).has(t, http.StatusOK, `"rows":[]`)
}

// compareArms checks the experiment's compare has a row per run and sums each arm's runs, all passing.
func compareArms(t *testing.T, mia *browser, arms map[string]int) {
	t.Helper()
	var got struct {
		Arms []domain.ArmSum
		Rows []struct{ Arm, Verdict string }
	}
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/experiments/launcher")).body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 8 || len(got.Arms) != 2 {
		t.Fatalf("the compare %+v, want 8 rows on 2 arms", got)
	}
	for _, a := range got.Arms {
		if a.Runs != arms[a.Arm] || a.Pass != a.Runs {
			t.Errorf("arm %+v, want %d runs, all passed", a, arms[a.Arm])
		}
	}
}

// runInExperiment runs the dependency spec, checks the task took an arm as its harness, locks it as its first start
// does and ends it passing.
func (r *tryRig) runInExperiment(mia *browser, h *hookRig) domain.Task {
	r.t.Helper()
	before := r.ids()
	mia.call(req{method: http.MethodPost, path: "/api/task-specs/Dependency%20check/run", json: true, body: `{"input":"example-org/shop-web"}`}).has(r.t, http.StatusOK)
	id := newIDs(before, r.ids())[0]
	tk := h.load(id)
	if arm := tk.Experiments["launcher"]; arm != tk.Harness || (arm != "claude" && arm != "grok") {
		r.t.Fatalf("harness %q, experiments %v", tk.Harness, tk.Experiments)
	}
	_, db := r.app.tasks()
	if _, err := db.KeepLock(context.Background(), tk.ID, domain.Lock{Repos: []domain.LockRepo{{Repo: tk.Repo.String()}}, Experiments: tk.Experiments}); err != nil {
		r.t.Fatal(err)
	}
	h.ended(id, "Pass: no CVE open")
	return tk
}
