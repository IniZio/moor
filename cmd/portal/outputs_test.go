package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

type outputsOf struct {
	Task struct {
		Outputs []struct {
			Kind, URL, Title string
			Draft            bool
		} `json:"outputs"`
	} `json:"task"`
	Tasks []struct {
		ID      string            `json:"id"`
		Outputs []json.RawMessage `json:"outputs"`
	} `json:"tasks"`
}

func TestAWriteTheProxyReportsShowsInTheTaskJSONOnceByItsLink(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	report := func(body string) reply {
		return a.do(asProxy(http.MethodPost, "/internal/tasks/41/outputs", tk.mint("41", domain.BoxProxy), body))
	}
	draft := `{"kind":"pull_request","url":"https://github.com/example-org/shop-web/pull/12","title":"Fix checkout","draft":true}`
	report(draft).has(t, http.StatusNoContent)
	report(draft).has(t, http.StatusNoContent)
	report(`{"kind":"branch_push","url":"https://github.com/example-org/shop-web/tree/fix","title":"fix"}`).has(t, http.StatusNoContent)
	report(`{"kind":"pull_request","url":"https://github.com/example-org/shop-web/pull/12","title":"Fix checkout"}`).has(t, http.StatusNoContent)

	var one outputsOf
	got := a.do(get("Mia", "/api/tasks/41"))
	got.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(got.body), &one); err != nil || len(one.Task.Outputs) != 2 {
		t.Fatalf("%v: %s", err, got.body)
	}
	pr, branch := one.Task.Outputs[0], one.Task.Outputs[1]
	if pr.Kind != "pull_request" || pr.URL != "https://github.com/example-org/shop-web/pull/12" || pr.Title != "Fix checkout" || pr.Draft {
		t.Errorf("the pull request, marked ready after its draft: %+v", pr)
	}
	if branch.Kind != "branch_push" || branch.URL != "https://github.com/example-org/shop-web/tree/fix" {
		t.Errorf("the branch: %+v", branch)
	}
	var list outputsOf
	got = a.do(get("Mia", "/api/tasks"))
	if err := json.Unmarshal([]byte(got.body), &list); err != nil {
		t.Fatal(err)
	}
	for _, it := range list.Tasks {
		if want := map[string]int{"41": 2}[it.ID]; len(it.Outputs) != want {
			t.Errorf("task %s lists %d outputs, want %d", it.ID, len(it.Outputs), want)
		}
	}
}

func TestAnOutputReportNeedsTheTasksTokenAndAWebLink(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	body := `{"kind":"issue","url":"https://github.com/example-org/shop-web/issues/3"}`
	a.do(asProxy(http.MethodPost, "/internal/tasks/41/outputs", tk.mint("42", domain.BoxProxy), body)).has(t, http.StatusUnauthorized)
	for _, bad := range []string{
		`{"kind":"deploy","url":"https://github.com/example-org/shop-web"}`,
		`{"kind":"issue","url":"javascript:alert(1)"}`,
	} {
		a.do(asProxy(http.MethodPost, "/internal/tasks/41/outputs", tk.mint("41", domain.BoxProxy), bad)).has(t, http.StatusBadRequest)
	}
	a.do(get("Mia", "/api/tasks/41")).has(t, http.StatusOK, `"outputs":[]`)
}
