package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// relaunched stores what a relaunch of an older desk left: the open asks but a proposal superseded, and one superseded
// row of the task's stream for each. Nothing in the portal closes asks that way now, but those asks are stored still.
// The task keeps its state: no move of it went with that relaunch now.
func relaunched(t *testing.T, a *app, id string) {
	t.Helper()
	ctx := context.Background()
	svc, db := a.tasks()
	list, err := db.Asks(ctx, domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SupersedeAsks(ctx, domain.TaskID(id)); err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if !x.Answered && !x.Superseded && x.Kind != domain.AskPropose {
			if _, err := svc.RecordAsk(ctx, domain.TaskID(id), domain.AskDataOf(x, domain.AskSuperseded)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestTheSupersedeRouteOfOlderDesksIsAnUnknownPathAndLeavesTheTaskAndItsAsksAlone(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	open := a.asked(id, "Which greeting?")
	token := a.taskToken(id)
	gone := a.do(asProxy(http.MethodPost, "/internal/tasks/"+id+"/asks/supersede", token, ""))
	unknown := a.do(asProxy(http.MethodPost, "/internal/tasks/"+id+"/nowhere", token, ""))
	if gone.code != unknown.code || gone.body != unknown.body || unknown.code != http.StatusNotFound {
		t.Errorf("the supersede route gave %d %q, want what an unknown path gives: %d %q", gone.code, gone.body, unknown.code, unknown.body)
	}
	_, db := a.tasks()
	if got, err := db.Load(context.Background(), domain.TaskID(id)); err != nil || got.State != domain.Waiting {
		t.Errorf("the task is %s (%v), want it still waiting on its ask", got.State, err)
	}
	if asks, err := db.Asks(context.Background(), domain.TaskID(id)); err != nil || len(asks) != 1 || asks[0].ID != open.ID || !asks[0].Open() {
		t.Errorf("asks %+v (%v), want the one ask still open", asks, err)
	}
}

func TestTheAskRouteOfOlderDesksIsAnUnknownPathAndKeepsNoAsk(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	body := `{"key":"q1","kind":"question","text":"Which greeting?","answer":"howdy"}`
	gone := a.do(asProxy(http.MethodPost, "/internal/tasks/41/asks", a.taskToken("41"), body))
	unknown := a.do(asProxy(http.MethodPost, "/internal/tasks/41/nowhere", a.taskToken("41"), body))
	if gone.code != unknown.code || gone.body != unknown.body || unknown.code != http.StatusNotFound {
		t.Errorf("the old ask route gave %d %q, want what an unknown path gives: %d %q", gone.code, gone.body, unknown.code, unknown.body)
	}
	if asks, err := a.store().Asks(context.Background(), "41"); err != nil || len(asks) != 0 {
		t.Errorf("asks %+v (%v), want none", asks, err)
	}
}

func TestAnAskAnOlderRelaunchSupersededIsListedAndTakesNoAnswerWhileTheNewAskStaysOpen(t *testing.T) {
	t.Parallel()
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
	a.asked(id, "Which greeting?")
	relaunched(t, a, id)
	a.asked(id, "Hello or howdy?")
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

func TestAnAnswerToTheAskToolKeepsWhyItDidNotReachTheAgent(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	_, db := a.tasks()
	ask, err := db.AddAsk(context.Background(), domain.Ask{Task: domain.TaskID(id), Key: "ask-1", Kind: domain.AskQuestion, Text: "Which greeting?", Delivery: domain.AnswerDue})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + id + "/asks/" + strconv.FormatInt(ask.ID, 10)
	a.do(req{method: http.MethodPost, path: path + "/answer", person: "Mia", json: true, body: `{"answer":"howdy"}`}).
		has(t, http.StatusOK, `"answer":"howdy"`, `"delivery":"failed"`, `"undelivered":"`)
	a.do(req{method: http.MethodGet, path: "/api/tasks/" + id + "/asks", person: "Mia"}).has(t, http.StatusOK, `"delivery":"failed"`)
	a.do(req{method: http.MethodPost, path: path + "/deliver", person: "Mia", json: true, body: "{}"}).has(t, http.StatusOK, `"delivery":"failed"`)
	a.asked(id, "Hello or howdy?")
	a.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(ask.ID+1, 10) + "/deliver", person: "Mia", json: true, body: "{}"}).
		has(t, http.StatusConflict, "only an answer that did not reach the agent")
}

func TestATaskWithTwoOpenAsksWaitsUntilBothAreAnswered(t *testing.T) {
	t.Parallel()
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
	first := a.asked(id, "Which greeting?")
	second := a.asked(id, "Which port?")
	for i, got := range []domain.Ask{first, second} {
		a.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(got.ID, 10) + "/answer", person: "Mia", json: true, body: `{"answer":"yes"}`}).has(t, http.StatusOK)
		if want := []domain.State{domain.Waiting, domain.Running}[i]; state() != want {
			t.Fatalf("after answer %d the task is %s, want %s", i+1, state(), want)
		}
	}
}

func TestAnAnswerIsClaimedForTypingOnce(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := domain.TaskID(runningPlain(t, a, ""))
	_, db := a.tasks()
	ctx := context.Background()
	ask, err := db.AddAsk(ctx, domain.Ask{Task: id, Key: "ask-1", Kind: domain.AskQuestion, Text: "Which greeting?", Delivery: domain.AnswerDue})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimAsk(ctx, id, ask.ID); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("claim of an unanswered ask: %v", err)
	}
	if got, err := db.AnswerAsk(ctx, id, ask.ID, "howdy", "", "Mia"); err != nil || got.AnsweredAt.IsZero() {
		t.Fatalf("answer: %+v %v", got, err)
	}
	if got, err := db.ClaimAsk(ctx, id, ask.ID); err != nil || got.Delivery != domain.AnswerDelivered {
		t.Fatalf("first claim: %+v %v", got, err)
	}
	if _, err := db.ClaimAsk(ctx, id, ask.ID); !errors.Is(err, domain.ErrRefused) {
		t.Fatalf("second claim: %v", err)
	}
	if _, err := db.DeliverAsk(ctx, id, ask.ID, domain.AnswerUndelivered, "The runner is reconnecting to the portal."); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ClaimAsk(ctx, id, ask.ID); err != nil || got.Delivery != domain.AnswerDelivered || got.Undelivered != "" {
		t.Fatalf("claim of a failed answer: %+v %v", got, err)
	}
}

// askRowSeen reads the stream to its next ask row, and fails unless it is want as event/kind/text/answer.
func askRowSeen(t *testing.T, stream <-chan frame, want string) {
	t.Helper()
	for {
		var row struct {
			Kind string `json:"kind"`
			Data struct {
				Ask    int64  `json:"ask"`
				Kind   string `json:"kind"`
				Event  string `json:"event"`
				Text   string `json:"text"`
				Answer string `json:"answer"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(next(t, stream).data), &row); err != nil {
			t.Fatal(err)
		}
		if row.Kind != "ask" {
			continue
		}
		if got := row.Data.Event + "/" + row.Data.Kind + "/" + row.Data.Text + "/" + row.Data.Answer; got != want || row.Data.Ask == 0 {
			t.Fatalf("ask row %+v, want %s", row.Data, want)
		}
		return
	}
}

func TestAskRowsReachTheTaskEventStreamWhenAnAskIsCreatedAndAnswered(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	stream := streamOf(t, a.handler, "/api/tasks/"+id+"/events", nil)
	a.asked(id, "Which greeting?")
	a.asked(id, "Which greeting?")
	askRowSeen(t, stream, "created/question/Which greeting?/")
	var list struct {
		Asks []jsonAskRow `json:"asks"`
	}
	if err := json.Unmarshal([]byte(a.do(req{method: http.MethodGet, path: "/api/tasks/" + id + "/asks", person: "Mia"}).body), &list); err != nil {
		t.Fatal(err)
	}
	a.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(list.Asks[0].ID, 10) + "/answer", person: "Mia", json: true, body: `{"answer":"howdy"}`}).has(t, http.StatusOK)
	askRowSeen(t, stream, "answered/question/Which greeting?/howdy")
	a.asked(id, "Again?")
	askRowSeen(t, stream, "created/question/Again?/")
}

type jsonAskRow struct {
	ID         int64 `json:"id"`
	Answered   bool  `json:"answered"`
	Superseded bool  `json:"superseded"`
}

func runPageOf(a *app, id, query string) reply {
	return a.do(req{method: http.MethodGet, path: "/tasks/" + id + query, person: "Mia"})
}

func TestTheRunPageShowsAnOpenAskWithItsOptionsAndThenHowEachAskEnded(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	a.asked(id, "Which greeting?")
	relaunched(t, a, id)
	a.asked(id, "Hello or howdy? Both fit.")
	runPageOf(a, id, "").has(t, http.StatusOK, "claude asks", "Hello or howdy?</h3>", "Both fit.</p>", `data-answer="hello"`, `data-answer="howdy"`,
		"Which greeting?", "superseded: claude was relaunched")
	var list struct {
		Asks []jsonAskRow `json:"asks"`
	}
	if err := json.Unmarshal([]byte(a.do(req{method: http.MethodGet, path: "/api/tasks/" + id + "/asks", person: "Mia"}).body), &list); err != nil {
		t.Fatal(err)
	}
	a.do(req{method: http.MethodPost, path: "/api/tasks/" + id + "/asks/" + strconv.FormatInt(list.Asks[1].ID, 10) + "/answer", person: "Mia", json: true, body: `{"answer":"howdy"}`}).has(t, http.StatusOK)
	page := runPageOf(a, id, "")
	page.has(t, http.StatusOK, "Hello or howdy?</span>", "howdy · Mia")
	if strings.Contains(page.body, "claude asks") {
		t.Error("the answered ask still shows as open")
	}
}

func TestTheRunPageShowsTheTaskLockAndDiffsItWithAnotherTask(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	_, db := a.tasks()
	lock := domain.Lock{Repos: []domain.LockRepo{{Repo: "example-org/shop-web", Commit: "d3c1c85aa"}}, Home: "4e1a9c2bb", Runner: "886", Model: "claude-sonnet-4-5"}
	first, second := runningPlain(t, a, ""), runningPlain(t, a, "")
	other := lock
	other.Runner = "885"
	for id, l := range map[string]domain.Lock{first: lock, second: other} {
		if _, err := db.KeepLock(context.Background(), domain.TaskID(id), l); err != nil {
			t.Fatal(err)
		}
	}
	runPageOf(a, first+"/activity", "").has(t, http.StatusOK, "shop-web@d3c1c85 · home@4e1a9c2 · runner 886 · claude-sonnet-4-5")
	runPageOf(a, first+"/activity", "?lockwith="+second).has(t, http.StatusOK, "1 field differs from #"+second+", 11 the same", `id="lock" open`, `data-changed`)
	runPageOf(a, first+"/activity", "?lockwith=999999").has(t, http.StatusOK, "No task #999999 you can see")
}
