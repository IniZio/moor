package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The Try page compares a draft's runs by the case rows of the draft's own check table, which the saved version it is
// tried against does not declare.
func TestADraftTryComparesItsCandidateRunsByTheDraftsCheckTable(t *testing.T) {
	t.Parallel()
	r := newTryRigWith(t, "", withStore(t))
	mia := r.as(homeWriter)
	b, _ := json.Marshal(map[string]any{"base": 1, "text": dependencySpec + savedWords})
	mia.call(req{method: http.MethodPut, path: "/api/task-specs/" + depSlug, json: true, body: string(b)}).has(t, http.StatusOK, `"version":2`)
	start, _ := json.Marshal(map[string]any{"spec": "Dependency check", "cases": []string{"example-org/shop-web"}, "spec_text": dependencySpec + draftOutputs, "runs": 2})
	mia.call(req{method: http.MethodPost, path: "/api/tries", json: true, body: string(start)}).has(t, http.StatusCreated, `"url":"/tries/1"`)
	var tried struct{ Rows []struct{ Arm, Task string } }
	if err := json.Unmarshal([]byte(mia.call(get("", "/api/tries/1")).body), &tried); err != nil || len(tried.Rows) != 4 {
		t.Fatalf("the Try's rows %+v, %v, want two runs per arm", tried.Rows, err)
	}
	for _, row := range tried.Rows {
		r.publishDraftRun(row.Arm, row.Task)
	}
	mia.call(get("", "/tries/1")).has(t, http.StatusOK, "2 of 2 cases agree in 2 runs", "1 of 1 cases agree in 2 runs")
}

// publishDraftRun runs task and publishes what its arm writes: the baseline a report in the saved words, the candidate a
// report and the draft's cases table, with a Fail and a Blocked row.
func (r *tryRig) publishDraftRun(arm, task string) {
	r.t.Helper()
	(&hookRig{app: r.app, fake: r.gh, portal: r.portal}).running(task)
	table := "| Case | What happened | Result |\n|---|---|---|\n| `left-pad` | 2.0 | Upgraded |\n"
	type publish struct {
		output string
		f      file
		sum    string
	}
	publishes := []publish{{"", file{"report.md", "text/markdown; charset=utf-8", table}, table}}
	if arm == "cand" {
		publishes = []publish{
			{"report", file{"report.md", "text/markdown; charset=utf-8", "# Run\n"}, "# Run\n"},
			{"cases", file{"cases.json", "application/json", `[{"case":"a","result":"Fail"},{"case":"b","result":"Blocked","reason":"no key"}]`}, ""},
		}
	}
	for _, p := range publishes {
		if err := r.publishArm(task, p.output, []file{p.f}, p.sum); err != nil {
			r.t.Fatal(err)
		}
	}
}
