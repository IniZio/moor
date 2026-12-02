package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func askReq(id, token, key, text string) req {
	body, _ := json.Marshal(map[string]any{"key": key, "text": text, "options": []string{"hello", "howdy"}})
	return req{method: http.MethodPost, path: "/internal/tasks/" + id + "/asks", json: true, body: string(body), headers: map[string]string{"Authorization": "Bearer " + token}}
}

func supersedeReq(id, token string) req {
	return req{method: http.MethodPost, path: "/internal/tasks/" + id + "/asks/supersede", headers: map[string]string{"Authorization": "Bearer " + token}}
}

func TestARelaunchSupersedesTheOpenAskOfTheDeadSessionAndOnlyTheNewAskStaysOpen(t *testing.T) {
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	_, db := a.tasks()
	state := func() domain.State {
		got, err := db.Load(context.Background(), domain.TaskID(id))
		if err != nil {
			t.Fatal(err)
		}
		return got.State
	}
	a.do(askReq(id, a.taskToken(id), "k1", "Which greeting?")).has(t, http.StatusOK, `"answered":false`)
	a.do(supersedeReq(id, a.taskToken("other"))).has(t, http.StatusUnauthorized)
	a.do(supersedeReq(id, a.taskToken(id))).has(t, http.StatusOK)
	if s := state(); s != domain.Running {
		t.Fatalf("after the relaunch the task is %s, want running", s)
	}
	a.do(askReq(id, a.taskToken(id), "k2", "Hello or howdy?")).has(t, http.StatusOK, `"answered":false`)
	var list struct {
		Asks []jsonAskRow `json:"asks"`
	}
	if err := json.Unmarshal([]byte(a.do(req{method: http.MethodGet, path: "/api/tasks/" + id + "/asks", person: "Mia"}).body), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Asks) != 2 || !list.Asks[0].Superseded || list.Asks[0].Answered || list.Asks[1].Superseded || list.Asks[1].Answered {
		t.Fatalf("asks %+v, want the first superseded and the second open", list.Asks)
	}
	answer := func(ask int64) reply {
		return a.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(ask, 10) + "/answer", person: "Mia", json: true, body: `{"answer":"howdy"}`})
	}
	answer(list.Asks[0].ID).has(t, http.StatusConflict, "superseded")
	if s := state(); s != domain.Waiting {
		t.Fatalf("an answer to the superseded ask moved the task to %s", s)
	}
	answer(list.Asks[1].ID).has(t, http.StatusOK, `"answer":"howdy"`)
	if s := state(); s != domain.Running {
		t.Fatalf("after the answer the task is %s, want running", s)
	}
}

type jsonAskRow struct {
	ID         int64 `json:"id"`
	Answered   bool  `json:"answered"`
	Superseded bool  `json:"superseded"`
}
