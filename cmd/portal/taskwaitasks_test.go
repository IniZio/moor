package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnAskWhileATaskWaitsForTheTasksItStartedIsRefusedAndTheWaitStands(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	svc, db := a.tasks()
	ctx := context.Background()
	if _, err := svc.WaitForStarted(ctx, domain.TaskID(id)); err != nil {
		t.Fatal(err)
	}
	a.do(askReq(id, a.taskToken(id), "k1", "Which greeting?")).has(t, http.StatusConflict, "end your turn", domain.StartsEndedPrefix)
	if list, err := db.Asks(ctx, domain.TaskID(id)); err != nil || len(list) != 0 {
		t.Errorf("asks %+v, %v; want the refused ask not kept", list, err)
	}
	if got, err := db.Load(ctx, domain.TaskID(id)); err != nil || !got.WaitsForStarted() {
		t.Errorf("task %s waiting for %q, %v; want still waiting for its started tasks", got.State, got.Awaits, err)
	}
}

func TestTaskWaitIsRefusedWhileTheTaskHasAnOpenAsk(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	id := runningPlain(t, a, "")
	_, db := a.tasks()
	ctx := context.Background()
	if _, err := db.AddAsk(ctx, domain.Ask{Task: domain.TaskID(id), Key: "ask-1", Kind: domain.AskQuestion, Text: "Which greeting?", Delivery: domain.AnswerDue}); err != nil {
		t.Fatal(err)
	}
	text, isErr := toolText(t, a.do(toolCall(id, a.taskToken(id), "task_wait")))
	if !isErr || !strings.Contains(text, "open ask") {
		t.Errorf("error %v, text %q; want a refusal that names the open ask", isErr, text)
	}
	if got, err := db.Load(ctx, domain.TaskID(id)); err != nil || got.WaitsForStarted() {
		t.Errorf("task %s waiting for %q, %v; want it not waiting for started tasks", got.State, got.Awaits, err)
	}
}
