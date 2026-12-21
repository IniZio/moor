package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const pr14 = "https://github.com/example-org/shop-web/pull/14"

func TestTheBoxPolicyOfATaskCarriesThePullRequestsMoorsTasksOpenedOnItsRepository(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	earlier := fromSpec(seeded("47", 1, domain.Done, "Mia"), "dependency-audit")
	other := fromSpec(seeded("48", 2, domain.Done, "Mia"), "pr-review")
	baseline := measured("49")
	baseline.Spec = &domain.Spec{Name: "dependency-audit", File: "tasks/dependency-audit.yaml"}
	draft := pushing("51")
	draft.DraftOf = "dependency-audit"
	a.seed(pushing("46"), earlier, other, baseline, seeded("50", 3, domain.Done, "Mia"), draft)
	a.play("47", outputRow(t0, "pull_request", pr12, "Bump the lockfile", false))
	a.play("48", outputRow(t0, "pull_request", pr13, "Review notes", false))
	a.play("49", outputRow(t0, "pull_request", "https://portal.example.com/tasks/49/pulls/1", "Shadow", false))
	a.play("50", outputRow(t0, "pull_request", pr14, "By hand", false))

	policy := func(id string) reply {
		return a.do(asProxy(http.MethodGet, "/internal/policy/"+id, tk.mint(domain.TaskID(id), domain.BoxProxy), ""))
	}
	got := policy("46")
	got.has(t, http.StatusOK, `"own_pulls":["`+pr14+`","`+pr13+`","`+pr12+`"]`)
	got.lacks(t, "portal.example.com/tasks/49")
	policy("41").has(t, http.StatusOK, `"own_pulls":["`+pr14+`","`+pr13+`","`+pr12+`"]`)
	for _, id := range []string{"49", "51"} {
		policy(id).lacks(t, "own_pulls")
	}
}
