package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// owning is a running task whose grant on its own repository holds actions.
func owning(id string, actions ...domain.ForgeAction) domain.Task {
	t := seeded(id, 1, domain.Running, "Mia")
	t.Repos = []domain.TaskRepo{{Repo: t.Repo, Actions: actions}}
	return t
}

func TestThePolicyMarksNoPushExactlyWhenTheOwnGrantHasNeitherPushNorARule(t *testing.T) {
	t.Parallel()
	r := readRig(t)
	r.seed(owning("41", domain.ForgeRead), owning("42", domain.ForgeRead, domain.ForgePush), ruled(t, "43", domain.ForgeRead))
	for id, marked := range map[domain.TaskID]bool{"41": true, "42": false, "43": false} {
		for _, kind := range []domain.ProxyKind{domain.BoxProxy, domain.DeskProxy} {
			q := asProxy(http.MethodGet, "/internal/policy/"+string(id), newTokens(r.key).mint(id, kind), "")
			q.headers["Moor-Push-Rules"] = "1"
			got := r.do(q)
			if marked {
				got.has(t, http.StatusOK, `"no_own_push":true`)
			} else {
				got.has(t, http.StatusOK)
				got.lacks(t, "no_own_push")
			}
		}
	}
}
