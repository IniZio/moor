package main

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A start answered with a task another run started already hands that task to this run too: its wait covers it.
func TestTaskWaitCoversATaskAStartHandedOverThatAnotherRunStarted(t *testing.T) {
	t.Parallel()
	a := startApp(t)
	other := fromSpec(seeded("72", 5, domain.Running, ""), "regression-check")
	other.SpecVersion = 1
	a.seed(other)
	first, _ := a.startTool("71", "project-map", "need A")
	child := regexp.MustCompile(`^started task (\d+)`).FindStringSubmatch(first)
	if child == nil {
		t.Fatalf("first start answered %q", first)
	}
	again, isErr := a.startTool("72", "project-map", "need A")
	if isErr || !strings.HasSuffix(again, "nothing started\n") {
		t.Fatalf("error %v, the second start answered %q", isErr, again)
	}
	got, err := a.store().StartedBy(context.Background(), "72")
	if err != nil || len(got) != 1 || string(got[0].ID) != child[1] {
		t.Fatalf("tasks handed to 72 = %v, %v; want task %s", got, err, child[1])
	}
	text, isErr := toolText(t, a.do(toolCall("72", a.taskToken("72"), "task_wait")))
	if isErr || !strings.HasPrefix(text, "Waiting for project-map #"+child[1]) {
		t.Errorf("error %v, task_wait answered %q; want it to wait for task %s", isErr, text, child[1])
	}
}
