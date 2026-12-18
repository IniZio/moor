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
