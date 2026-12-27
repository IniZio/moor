package task_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// Every way a task is made says whether a person waits on it.
func TestEachWayATaskIsMadeSaysWhetherAPersonWaitsOnIt(t *testing.T) {
	person, bot := &domain.Task{PersonWaits: true}, &domain.Task{}
	ev := func(by domain.Person, byPerson bool, parent *domain.Task) func(*harness, domain.TaskID) task.Outcome {
		return func(h *harness, id domain.TaskID) task.Outcome {
			in := h.evInFrom(id, source, "acme/app#"+string(id), "rev-1")
			in.By, in.ByPerson, in.Parent = by, byPerson, parent
			return h.ok(h.svc.StartByEvent(h.ctx(), in))
		}
	}
	prepare := func(by domain.Person) func(*harness, domain.TaskID) task.Outcome {
		return func(h *harness, id domain.TaskID) task.Outcome {
			return h.ok(h.svc.StartPrepare(h.ctx(), domain.PrepareStart{ID: id, Repo: h.repo, Commit: "c1", By: by, Prompt: "prepare", Mark: domain.Prepare{Machine: "m1", Key: "k-" + string(id)}}))
		}
	}
	cases := []struct {
		name string
		make func(*harness, domain.TaskID) task.Outcome
		want bool
	}{
		{"a prompt a person typed in the portal, MCP, Slack or a GitHub mention", func(h *harness, id domain.TaskID) task.Outcome {
			return h.ok(h.svc.StartByPerson(h.ctx(), task.StartInput{ID: id, Repo: h.repo, Prompt: "p", By: "ann"}))
		}, true},
		{"a retry a person pressed", func(h *harness, id domain.TaskID) task.Outcome {
			old := h.start(domain.Plain, "")
			h.slot(old)
			h.ok(h.report(old, task.Report{Kind: task.PartFailed}))
			return h.ok(h.svc.Retry(h.ctx(), id, old, "bob"))
		}, true},
		{"a rebuild a person pressed", prepare("ann"), true},
		{"a Prepare task the setup service started", prepare("event:setup"), false},
		{"a Run, a Try or a saved task a mention named", ev("ann", false, nil), true},
		{"an event on a pull request a person opened", ev("", true, nil), true},
		{"an event on a pull request a bot opened", ev("", false, nil), false},
		{"a schedule", ev("", false, nil), false},
		{"a task a person's task started", ev("", false, person), true},
		{"a task a bot's task started", ev("", true, bot), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			if got := c.make(h, "made").Task.PersonWaits; got != c.want {
				t.Errorf("person waits = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAMessageThatReopensATaskNobodyWaitedOnMakesItOneAPersonWaitsOn(t *testing.T) {
	h := newHarness(t)
	id := h.doneAfterTurn(domain.Evented)
	if h.get(id).PersonWaits {
		t.Fatal("an event task nobody wrote is waited on before the message")
	}
	h.released(id)
	if got := h.ok(h.svc.Reopen(h.ctx(), id, line("mia", "also add a test"))).Task; got.State != domain.Queued || !got.PersonWaits {
		t.Fatalf("after the message: %s, person waits %v; want queued and waited on", got.State, got.PersonWaits)
	}
}
