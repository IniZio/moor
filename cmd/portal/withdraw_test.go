package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// withdrawReq is publishReq with withdrawals.
func withdrawReq(id, token, key, page string, w ...domain.Withdrawal) req {
	body, _ := json.Marshal(map[string]any{"line": "ok", "page": page, "key": key, "withdraw": w})
	return req{
		method: http.MethodPost, path: "/internal/tasks/" + id + "/results", json: true, body: string(body),
		headers: map[string]string{"Authorization": "Bearer " + token},
	}
}

func TestAWithdrawnVersionAnswersGoneAndTheTaskSaysWhy(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	tok := a.taskToken(id)
	a.do(publishReq(id, tok, "k1", "ok", "<p>token ghp_abc</p>")).has(t, http.StatusOK)
	a.do(get("Mia", "/results/"+id+"/1")).has(t, http.StatusOK)
	why := domain.Withdrawal{Version: 1, Reason: "it showed part of a token"}
	second := decodeReceipt(t, a.do(withdrawReq(id, tok, "k2", "<p>clean</p>", why)))
	if second.Version != 2 {
		t.Fatalf("receipt %+v", second)
	}
	gone := a.do(get("Mia", "/results/"+id+"/1"))
	if gone.code != http.StatusGone || !strings.Contains(gone.body, "Version 1 was withdrawn by version 2: it showed part of a token") || strings.Contains(gone.body, "ghp_abc") {
		t.Fatalf("the withdrawn page: %d %q", gone.code, gone.body)
	}
	a.do(get("Mia", "/results/"+id+"/2")).has(t, http.StatusOK, "<p>clean</p>")
	a.do(get("", "/results/"+id+"/1")).has(t, http.StatusUnauthorized)

	again := decodeReceipt(t, a.do(withdrawReq(id, tok, "k2", "<p>clean</p>", why)))
	if again.Version != 2 {
		t.Fatalf("a repeated call made %+v", again)
	}
	withdrawnInTheAPI(t, a, id, why)
	run := a.do(get("Mia", "/tasks/"+id))
	run.has(t, http.StatusOK, "<s>v1</s>", why.Reason)
	if strings.Contains(run.body, "/results/"+id+"/1\"") {
		t.Errorf("the Run page still links the withdrawn version")
	}
}

func withdrawnInTheAPI(t *testing.T, a *app, id string, why domain.Withdrawal) {
	t.Helper()
	var snap struct {
		Versions []struct {
			Version        int     `json:"version"`
			WithdrawnAt    *string `json:"withdrawn_at"`
			WithdrawnBy    int     `json:"withdrawn_by"`
			WithdrawReason string  `json:"withdraw_reason"`
		} `json:"versions"`
	}
	res := a.do(get("Mia", "/api/tasks/"+id))
	if err := json.Unmarshal([]byte(res.body), &snap); err != nil || len(snap.Versions) != 2 {
		t.Fatalf("%v in %s", err, res.body)
	}
	if v := snap.Versions[0]; v.WithdrawnAt == nil || v.WithdrawnBy != 2 || v.WithdrawReason != why.Reason {
		t.Errorf("the withdrawn version in the API: %+v", v)
	}
	if v := snap.Versions[1]; v.WithdrawnAt != nil || v.WithdrawnBy != 0 {
		t.Errorf("the standing version in the API: %+v", v)
	}
}

func TestAWithdrawalOfALaterOrTheSameVersionIsRefused(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.withRepos()
	id := runningPlain(t, a, "")
	tok := a.taskToken(id)
	a.do(publishReq(id, tok, "k1", "ok", "<p>one</p>")).has(t, http.StatusOK)
	for _, w := range []domain.Withdrawal{{Version: 2, Reason: "r"}, {Version: 1, Reason: ""}, {Version: 1, Reason: "two\nlines"}} {
		a.do(withdrawReq(id, tok, "k2", "<p>two</p>", w)).has(t, http.StatusBadRequest)
	}
	_, db := a.tasks()
	if v, _ := db.Versions(context.Background(), domain.TaskID(id)); len(v) != 1 || v[0].WithdrawnBy != 0 {
		t.Fatalf("a refused withdrawal left %+v", v)
	}
	a.do(get("Mia", "/results/"+id+"/1")).has(t, http.StatusOK)
}

func TestTheOneCommentMovesToTheVersionThatWithdrawsTheOneItLinked(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/pr-evidence.yaml": reviewedSpec})
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	tok := r.taskToken(id)
	r.do(publishReq(id, tok, "k1", "v1", "<h1>v1</h1>")).has(t, http.StatusOK)
	r.do(publishReq(id, tok, "k2", "v2", "<h1>v2</h1>")).has(t, http.StatusOK)
	r.do(withdrawReq(id, tok, "k3", "<h1>v3</h1>", domain.Withdrawal{Version: 2, Reason: "a wrong claim"})).has(t, http.StatusOK)
	comments := r.fake.Comments()
	if len(comments) != 1 || !strings.Contains(comments[0].Body, "/results/"+id+"/3") || strings.Contains(comments[0].Body, "/results/"+id+"/2") {
		t.Fatalf("comments = %+v", comments)
	}
}
