package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// deskAnswer posts what an older desk image posts when a person typed answer into the terminal while ask key was open.
func deskAnswer(task, token, key, kind, answer string) req {
	body, _ := json.Marshal(map[string]any{"key": key, "kind": kind, "text": "Which greeting?", "answer": answer})
	return asProxy(http.MethodPost, "/internal/tasks/"+task+"/asks", token, string(body))
}

func taskState(t *testing.T, a *app, id string) domain.State {
	t.Helper()
	task, err := a.store().Load(context.Background(), domain.TaskID(id))
	if err != nil {
		t.Fatal(err)
	}
	return task.State
}

func TestATasksAgentCannotApplyItsOwnRepoSpecProposalThroughTheDeskAskRoute(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.saveSpec(shopWeb, 0, specV1)
	a.proposedSpec("41", "s1", "Allow fonts.example.com", specSecrets)
	a.do(deskAnswer("41", a.taskToken("41"), "s1@v1", "question", "Apply")).has(t, http.StatusConflict, "a person decides a proposal")
	if spec, err := a.store().LatestRepoSpec(context.Background(), shopWeb); err != nil || spec.N != 1 {
		t.Fatalf("repo spec v%d (%v), want v1 untouched", spec.N, err)
	}
	if got := a.asksOf("41"); len(got) != 1 || got[0].Answer != "" {
		t.Fatalf("asks %+v, want the one proposal unanswered", got)
	}
	if s := taskState(t, a, "41"); s != domain.Waiting {
		t.Fatalf("the task is %s, want it still waiting on the proposal", s)
	}
}

func TestATasksAgentCannotSettleAHomeProposalThroughTheDeskAskRoute(t *testing.T) {
	t.Parallel()
	r := newEditRig(t)
	id := runningPlain(t, r.app, "")
	r.app.do(proposeReq(id, r.app.taskToken(id), "p1")).has(t, http.StatusOK)
	_, db := r.app.tasks()
	revert := domain.Ask{
		Task: domain.TaskID(id), Key: "revert", Kind: domain.AskPropose, Text: "Held-out lost: revert?",
		Options: []string{domain.RevertAnswer, domain.KeepAnswer}, Branch: "moor/held-out-revert-abc",
	}
	if _, err := db.AddAsk(context.Background(), revert); err != nil {
		t.Fatal(err)
	}
	r.app.do(deskAnswer(id, r.app.taskToken(id), "p1", "question", "merge")).has(t, http.StatusConflict, "a person decides a proposal")
	r.app.do(deskAnswer(id, r.app.taskToken(id), "revert", "question", domain.RevertAnswer)).has(t, http.StatusConflict, "a person decides a proposal")
	asks, err := db.Asks(context.Background(), domain.TaskID(id))
	if err != nil || len(asks) != 2 || asks[0].Answered || asks[1].Answered {
		t.Fatalf("asks %+v (%v), want both proposals unanswered", asks, err)
	}
	if s := taskState(t, r.app, id); s != domain.Running {
		t.Fatalf("the task is %s, want it still running", s)
	}
}

func TestADeskAskWhoseKindDiffersFromTheStoredAskOfItsKeyIsRefused(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.do(askReq("41", a.taskToken("41"), "q1@v0", "Which greeting?")).has(t, http.StatusOK, `"kind":"question"`)
	a.proposeSpec("41", "q1", "Allow fonts.example.com", specFonts).has(t, http.StatusConflict, "key q1@v0 holds a question")
	if got := a.asksOf("41"); len(got) != 1 || got[0].Kind != "question" || got[0].RepoSpec != nil {
		t.Fatalf("asks %+v, want the one question", got)
	}
}

func TestATerminalTypedAnswerToAQuestionOfAnOlderDeskImageStillAnswersIt(t *testing.T) {
	t.Parallel()
	a, _ := accessApp(t)
	a.do(askReq("41", a.taskToken("41"), "q1", "Which greeting?")).has(t, http.StatusOK, `"answered":false`)
	a.do(deskAnswer("41", a.taskToken("41"), "q1", "question", "howdy")).has(t, http.StatusOK, `"answer":"howdy"`, `"by":"terminal"`)
	if s := taskState(t, a, "41"); s != domain.Running {
		t.Fatalf("the task is %s after the answer, want it running again", s)
	}
}

func TestAServiceTokenCannotDecideARepoSpecProposal(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	ask := r.proposedSpec("21", "s1", "Allow fonts.example.com", specFonts)
	path := "/api/tasks/21/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	r.do(asService(http.MethodPost, path, tok, `{"answer":"Apply"}`)).has(t, http.StatusConflict, "a person decides a proposal")
	if _, err := r.store().LatestRepoSpec(context.Background(), shopWeb); err == nil {
		t.Error("a service token applied a repo spec proposal")
	}
}
