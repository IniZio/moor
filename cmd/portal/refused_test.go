package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

func refusedReq(id, token string) req {
	r := req{method: http.MethodGet, path: "/internal/tasks/" + id + "/refused"}
	if token != "" {
		r.headers = map[string]string{"Authorization": "Bearer " + token}
	}
	return r
}

func TestTheDeskReadsItsOwnTasksRefusedRequestsAndNoOthers(t *testing.T) {
	a, tk := accessApp(t)
	a.seed(seeded("43", 2, domain.Running, "Mia"))
	report := func(task string, proxy domain.ProxyKind, body string) {
		a.do(asProxy(http.MethodPost, "/internal/blocked", tk.mint(domain.TaskID(task), proxy), body)).has(t, http.StatusNoContent)
	}
	report("41", domain.BoxProxy, `{"task":"41","host":"registry.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)
	report("41", domain.BoxProxy, `{"task":"41","host":"registry.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)
	report("41", domain.BoxProxy, `{"task":"41","host":"fonts.example.com","port":443,"method":"GET","path":"/css","entry":"GET /css","reason":"host_not_allowed"}`)
	report("43", domain.BoxProxy, `{"task":"43","host":"other.example.com","port":443,"method":"CONNECT","entry":"*","reason":"host_not_allowed"}`)

	got := a.do(refusedReq("41", a.taskToken("41")))
	got.has(t, http.StatusOK, "registry.example.com", "fonts.example.com")
	got.lacks(t, "other.example.com")
	var list wire.RefusedList
	if err := json.Unmarshal([]byte(got.body), &list); err != nil || len(list.Refused) != 2 {
		t.Fatalf("%v in %s", err, got.body)
	}
	first, second := list.Refused[0], list.Refused[1]
	if first.Host != "registry.example.com" || first.Port != 443 || first.Method != "CONNECT" || first.Path != "" || first.Count != 2 || first.Reason != "host not allowed" || first.LastAt.IsZero() {
		t.Errorf("first %+v", first)
	}
	if second.Host != "fonts.example.com" || second.Method != "GET" || second.Path != "/css" || second.Count != 1 {
		t.Errorf("second %+v", second)
	}
}

func TestOnlyTheTasksOwnTokenReadsItsRefusedRequests(t *testing.T) {
	a, tk := accessApp(t)
	for name, r := range map[string]req{
		"a person with no token":    refusedReq("41", ""),
		"a person's own session":    {method: http.MethodGet, path: "/internal/tasks/41/refused", person: "Mia"},
		"a made-up token":           refusedReq("41", "task.AAAA"),
		"the desk proxy's token":    refusedReq("41", tk.mint("41", domain.DeskProxy)),
		"the Box proxy's token":     refusedReq("41", tk.mint("41", domain.BoxProxy)),
		"another task's task token": refusedReq("41", a.taskToken("43")),
	} {
		if got := a.do(r); got.code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401: %s", name, got.code, got.body)
		}
	}
	a.do(refusedReq("41", a.taskToken("41"))).has(t, http.StatusOK, `"refused":[]`)
}
