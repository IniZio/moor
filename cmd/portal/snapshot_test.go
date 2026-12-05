package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheSnapshotOfASpecStartedTaskNamesItsSpecFileHomeCommitEventAndFilledPrompt(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	tk := fromSpec(seeded("8", 0, domain.Running, "Mia"), "pr-evidence")
	tk.Event.Context = json.RawMessage(`{"number":7,"title":"Add a coupon field"}`)
	tk.HomeCommit = "9d8c7b6a5f4e3d2c1b0a9d8c7b6a5f4e3d2c1b0a"
	tk.Prompt = "Verify pull request 7 of example-org/shop-web: Add a coupon field."
	tk.ReviewPrompt = "Check that your page shows the coupon field."
	a.seed(tk)
	plain := seeded("9", 1, domain.Running, "Mia")
	a.seed(plain)

	var snap struct {
		Task struct {
			Prompt       string `json:"prompt"`
			ReviewPrompt string `json:"review_prompt"`
			SpecFile     string `json:"spec_file"`
			HomeCommit   string `json:"home_commit"`
			Event        *struct {
				Source  string          `json:"source"`
				Group   string          `json:"group"`
				Rev     string          `json:"rev"`
				Context json.RawMessage `json:"context"`
			} `json:"event"`
		} `json:"task"`
	}
	r := a.do(get("Mia", "/api/tasks/8"))
	r.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(r.body), &snap); err != nil {
		t.Fatal(err)
	}
	got := snap.Task
	if got.SpecFile != "tasks/pr-evidence.yaml" || got.HomeCommit != string(tk.HomeCommit) || got.Prompt != tk.Prompt || got.ReviewPrompt != tk.ReviewPrompt {
		t.Errorf("task = %+v, want the spec file, the home commit, the filled prompt and the review prompt", got)
	}
	if got.Event == nil || got.Event.Source != "github" || got.Event.Group != "pr-8" || got.Event.Rev != "rev8" || string(got.Event.Context) != string(tk.Event.Context) {
		t.Errorf("event = %+v, want the one that started the task", got.Event)
	}
	a.do(get("Mia", "/api/tasks/9")).lacks(t, "spec_file", "home_commit", "review_prompt", `"event"`)
}
