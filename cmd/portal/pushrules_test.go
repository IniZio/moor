package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ruled is a running task on shop-web whose grant there holds the push rule beside actions, as a start resolves it.
func ruled(t *testing.T, id string, actions ...domain.ForgeAction) domain.Task {
	t.Helper()
	task := fromSpec(seeded(id, 1, domain.Running, "Mia"), "maps")
	repos, err := domain.ResolveGrants([]domain.ForgeGrant{{
		Here: true, Actions: actions,
		Pushes: []domain.PushRule{{Branches: []string{"main"}, Paths: []string{"docs/**"}}},
	}}, task.Repo)
	if err != nil {
		t.Fatal(err)
	}
	task.Repos = repos
	return task
}

func (r *hookRig) proxyCall(method, path, body string, rules bool, task domain.TaskID) reply {
	q := asProxy(method, path, newTokens(r.key).mint(task, domain.BoxProxy), body)
	if rules {
		q.headers[wire.PushRulesHeader] = "1"
	}
	return r.do(q)
}

func TestAProxyThatStatesNoPushRulesGetsNoPushWhereAGrantHasARule(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(ruled(t, "41", domain.ForgeRead), ruled(t, "43", domain.ForgePush))
	for _, id := range []domain.TaskID{"41", "43"} {
		old := r.proxyCall(http.MethodGet, "/internal/policy/"+string(id), "", false, id)
		old.lacks(t, `"default_push"`, `"rules":[{"branches"`)
		r.proxyCall(http.MethodPost, "/internal/credentials/value", `{"task":"`+string(id)+`","credential":"github"}`, false, id).has(t, http.StatusOK)
		if _, perms := r.lastToken(t); perms["contents"] == "write" {
			t.Errorf("task %s: a proxy that states no push rules got a token that asks %v", id, perms)
		}

		now := r.proxyCall(http.MethodGet, "/internal/policy/"+string(id), "", true, id)
		now.has(t, http.StatusOK, `"default_push"`, `"branches":["main"]`)
		r.proxyCall(http.MethodPost, "/internal/credentials/value", `{"task":"`+string(id)+`","credential":"github"}`, true, id).has(t, http.StatusOK)
		if _, perms := r.lastToken(t); perms["contents"] != "write" {
			t.Errorf("task %s: a proxy that states push rules got a token that asks %v", id, perms)
		}
	}
}
