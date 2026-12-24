package web

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestASavedTasksSourceLineSaysHowItStarted(t *testing.T) {
	spec := &domain.Spec{Name: "Dependency check", File: "tasks/deps.yaml"}
	for _, c := range []struct {
		name string
		task domain.Task
		text *domain.EventText
		want string
	}{
		{"a hand run, no reader", domain.Task{Prompt: "Go", Spec: spec, StartedBy: "Mia", Event: &domain.Event{Source: "run", Group: "seed-7"}}, nil, "Dependency check · run by Mia"},
		{"a hand run, a reader with no words", domain.Task{Prompt: "Go", Spec: spec, StartedBy: "Mia", Event: &domain.Event{Source: "portal", Group: "g"}}, &domain.EventText{}, "Dependency check · run by Mia"},
		{"a schedule", domain.Task{Prompt: "Go", Spec: spec, StartedBy: domain.EventStarterPrefix + "portal", Event: &domain.Event{Source: "portal", Group: "g"}}, &domain.EventText{Subject: "schedule, daily 09:30", Starter: "a schedule"}, "Dependency check · schedule, daily 09:30"},
		{"a pull request", domain.Task{Prompt: "Go", Spec: spec, StartedBy: domain.EventStarterPrefix + "github", Event: &domain.Event{Source: "github", Group: "pr-9"}}, &domain.EventText{Subject: "Pull request #9", Verb: "opened", Actor: "Ken"}, "Dependency check · Pull request #9 opened by Ken"},
	} {
		task := taskIn("7", domain.Done)
		task.Prompt, task.Spec, task.StartedBy, task.Event = c.task.Prompt, c.task.Spec, c.task.StartedBy, c.task.Event
		deps := Deps{Now: func() time.Time { return start }}
		if c.text != nil {
			deps.Events = domain.EventReaders{c.task.Event.Source: fixedReader{*c.text}}
		}
		s := &server{deps: deps}
		v := s.run(context.Background(), task, (&script{id: "7"}).setUp().rows)
		if len(v.Thread.Items) == 0 || v.Thread.Items[0].Kind != itemSource || v.Thread.Items[0].Line != c.want {
			t.Errorf("%s: items %+v, want the source line %q", c.name, v.Thread.Items, c.want)
		}
	}
}

func TestTheStatusLineCountsOpenQuestionsAndNamesWhoWasAsked(t *testing.T) {
	open := func(toMe bool, to ...string) askView { return askView{State: askOpen, ToMe: toMe, ToNames: to} }
	for _, c := range []struct {
		name string
		asks []askView
		want string
	}{
		{"one to me", []askView{open(true, "Mia")}, "claude is waiting for your answer · 3m"},
		{"none listed", nil, "claude is waiting for your answer · 3m"},
		{"one to others", []askView{open(false, "Mia")}, "claude is waiting for Mia's answer · 3m"},
		{"one to several", []askView{open(false, "Mia", "Ken")}, "claude is waiting for Mia and Ken's answer · 3m"},
		{"two open", []askView{open(false, "Mia"), open(true, "Ken")}, "claude is waiting for 2 answers · 3m"},
		{"one open, one answered", []askView{open(true), {State: askAnswered}}, "claude is waiting for your answer · 3m"},
	} {
		v := runView{Live: true, Asking: true, Asks: c.asks, Facts: factsView{Harness: "claude", Dur: "3m"}}
		if got := v.statusLine(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAnOpenAskEndsTheThreadOutsideAnyFoldAndAnAnsweredOneStaysWhereItWasAsked(t *testing.T) {
	s := new(script)
	said(s, sec(10), "Reading.")
	tool(s, "a", "Read", "README.md", domain.ToolCompleted)
	s.add(sec(20), domain.KindAsk, domain.AskData{Ask: 1, Event: domain.AskCreated, Text: "Which greeting?"})
	tool(s, "b", "Bash", "npm test", domain.ToolCompleted)
	said(s, sec(40), "Waiting for your answer.")
	tool(s, "c", "Bash", "ls", domain.ToolInProgress)
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person fold agent tool" || kinds(th.Open) != "ask" {
		t.Fatalf("items = %q then %q, want the open ask on its own, out of the fold", got, kinds(th.Open))
	}
	s.add(sec(50), domain.KindAsk, domain.AskData{Ask: 1, Event: domain.AskAnswered, Text: "Which greeting?", Answer: "hello"})
	th = threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Items); got != "person fold agent tool" || kinds(th.Items[1].Nested) != "agent tool ask tool" {
		t.Errorf("items = %q, fold holds %q, want the answered ask folded where it was asked", got, kinds(th.Items[1].Nested))
	}
}

func TestAStoredSupersededRowClosesItsAskOnTheThread(t *testing.T) {
	s := new(script)
	said(s, sec(10), "Reading.")
	s.add(sec(20), domain.KindAsk, domain.AskData{Ask: 1, Event: domain.AskCreated, Text: "Which greeting?"})
	th := threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if kinds(th.Open) != "ask" {
		t.Fatalf("open = %q, want the ask open before anything closed it", kinds(th.Open))
	}
	s.add(sec(30), domain.KindAsk, domain.AskData{Ask: 1, Event: domain.AskSuperseded, Text: "Which greeting?"})
	th = threadOf(&promptLine{Text: "Do it", At: start}, s.rows, nil, "")
	if got := kinds(th.Open); got != "" {
		t.Errorf("open = %q, want the superseded ask closed and none left to answer", got)
	}
}

func TestTheStatusLineSaysWorkingOnlyOnceTheAgentRuns(t *testing.T) {
	cases := []struct {
		name string
		v    runView
		line string
		pose CharacterPose
	}{
		{"queued", runView{Live: true, Queued: true, NotStarted: true}, "Waiting for a machine · 0s", PoseWaiting},
		{"queued for a slot", runView{Live: true, Queued: true, NotStarted: true, WaitsFor: waitViewOf(domain.Wait{Kind: domain.WaitSlotsTaken})}, "Queued for a free slot · 0s", PoseWaiting},
		{"starting", runView{Live: true, NotStarted: true}, "Starting claude · 0s", PoseWaiting},
		{"up, no prompt yet", runView{Live: true}, "Starting claude · 0s", PoseWaiting},
		{"running", runView{Live: true, AgentRuns: true}, "claude is working · 0s", PoseWorking},
	}
	for _, c := range cases {
		c.v.Facts = factsView{Harness: "claude", Dur: "0s"}
		if got := c.v.statusLine(); got != c.line {
			t.Errorf("%s: status = %q, want %q", c.name, got, c.line)
		}
		if got := c.v.statusPose(); got != c.pose {
			t.Errorf("%s: pose = %q, want %q", c.name, got, c.pose)
		}
	}
}
