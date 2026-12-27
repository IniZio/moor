package main

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A Slack line to a failed or stopped task says in the thread what happened to the line and the two ways on, the Re-run
// button of the task's page and a new thread.
func TestASlackLineToAnEndedTaskThatCannotContinueIsAnsweredInItsThread(t *testing.T) {
	t.Parallel()
	const ways = " did not take your message. Press Re-run on its page, or mention moor in a new thread."
	ends := map[string]struct {
		end  func(p *slackReplica, id domain.TaskID) error
		note string
	}{
		"cancelled": {func(p *slackReplica, id domain.TaskID) error {
			_, err := p.tasks.Cancel(context.Background(), id)
			return err //nolint:wrapcheck // a test step
		}, "This task was stopped and" + ways},
		"failed": {func(p *slackReplica, id domain.TaskID) error {
			_, err := p.tasks.Report(context.Background(), id, task.Report{Kind: task.HarnessExited, Run: 1, Runner: "r1", Text: "exit status 1"})
			return err //nolint:wrapcheck // a test step
		}, "This task failed and" + ways},
	}
	for name, c := range ends {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			endedLineIsAnswered(t, c.end, c.note)
		})
	}
}

// endedLineIsAnswered starts a task in a Slack thread, ends it with end, and has Mei write in the thread, who reads note
// and the task's page link.
func endedLineIsAnswered(t *testing.T, end func(p *slackReplica, id domain.TaskID) error, note string) {
	t.Helper()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, shopChan+"/"+root.TS)
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := p.tasks.Report(context.Background(), th.Task, rep); err != nil {
			t.Fatal(err)
		}
	}
	if err := end(p, th.Task); err != nil {
		t.Fatal(err)
	}
	line := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackMei, Text: "also the footer", ThreadTS: root.TS})
	got, _ := p.db.Load(context.Background(), th.Task)
	es := r.fake.Ephemerals()
	want := note + " Open it in moor: <" + slackPublic + "/tasks/" + string(th.Task) + ">."
	if len(es) != 1 || es[0].User != slackMei || es[0].ThreadTS != root.TS || es[0].Text != want {
		t.Errorf("%s task, outcome %q, notes %+v, want %q to Mei in the thread", got.State, p.outcome(t, line.EventID), es, want)
	}
}
