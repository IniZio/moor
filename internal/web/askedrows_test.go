package web

import (
	"maps"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWaitingTaskNeedsOnlyThoseItsQuestionWasSentTo(t *testing.T) {
	repo := domain.RepoScope(domain.Repo{Host: "github.com", Path: "example-org/shop-web"})
	aud := domain.Audience{
		Watches: map[domain.Person]domain.Watches{"Ken": {repo: true}},
		Named: func(a domain.Ask) []domain.Person {
			if a.Text == "@Ana, which one?" {
				return []domain.Person{"Ana"}
			}
			return nil
		},
		Author: func(t domain.Task) domain.Person {
			if t.ID == "2" {
				return "Pat"
			}
			return ""
		},
	}
	byHand := taskIn("1", domain.Waiting)
	byEvent := taskIn("2", domain.Waiting)
	byEvent.StartedBy = domain.EventStarterPrefix + "github"
	ask := func(id domain.TaskID, text string) domain.Ask {
		return domain.Ask{Task: id, Kind: domain.AskQuestion, Text: text}
	}
	answered := ask("1", "?")
	answered.Answered = true
	for _, c := range []struct {
		name   string
		viewer domain.Person
		tasks  []domain.Task
		asks   []domain.Ask
		want   map[domain.TaskID]bool
	}{
		{"the starter is asked", "Mia", []domain.Task{byHand}, []domain.Ask{ask("1", "?")}, map[domain.TaskID]bool{"1": true}},
		{"someone not asked is not", "Sam", []domain.Task{byHand}, []domain.Ask{ask("1", "?")}, map[domain.TaskID]bool{}},
		{"a person named in the ask is asked", "Ana", []domain.Task{byHand}, []domain.Ask{ask("1", "@Ana, which one?")}, map[domain.TaskID]bool{"1": true}},
		{"a watcher is asked", "Ken", []domain.Task{byHand}, []domain.Ask{ask("1", "?")}, map[domain.TaskID]bool{"1": true}},
		{"the pull request author of an event task is asked", "Pat", []domain.Task{byEvent}, []domain.Ask{ask("2", "?")}, map[domain.TaskID]bool{"2": true}},
		{"nobody started by an event but its author is asked", "Mia", []domain.Task{byEvent}, []domain.Ask{ask("2", "?")}, map[domain.TaskID]bool{}},
		{"an answered ask asks no one", "Mia", []domain.Task{byHand}, []domain.Ask{answered}, map[domain.TaskID]bool{}},
	} {
		if got := askedTasks(c.asks, c.tasks, aud, c.viewer); !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestARowSaysNeedsYouToTheAskedAndWaitingToTheRest(t *testing.T) {
	for _, c := range []struct {
		name        string
		row         rowView
		word, glyph string
	}{
		{"asked", rowView{Group: domain.GroupRunning, Asking: true, Asked: true}, "Needs you", "needs"},
		{"not asked", rowView{Group: domain.GroupRunning, Asking: true}, "Waiting", "slot"},
		{"a prompt only a person can answer", rowView{Group: groupWaiting, Wait: waitShort[domain.WaitPerson]}, "Needs you", "needs"},
		{"a usage limit", rowView{Group: groupWaiting, Wait: waitShort[domain.WaitModelLimit]}, "Waiting", "slot"},
		{"running", rowView{Group: domain.GroupRunning}, "Running", "working"},
	} {
		if c.row.stateWord() != c.word || c.row.glyph() != c.glyph {
			t.Errorf("%s: %q with %q, want %q with %q", c.name, c.row.stateWord(), c.row.glyph(), c.word, c.glyph)
		}
	}
	if got := rowOf(domain.TaskListing{Task: taskIn("1", domain.Waiting)}, start, nil); !got.Asking || got.stateWord() != "Waiting" {
		t.Errorf("a waiting task's row is %+v", got)
	}
}

func TestTheTaskPageBarSaysNeedsYouWhenTheQuestionWentToTheViewer(t *testing.T) {
	v := runView{Row: rowView{Asking: true}, Facts: factsView{State: "Waiting"}, Asks: []askView{{State: askOpen, ToMe: false}}}
	if v.markAsked(); v.Facts.State != "Waiting" || v.Row.Asked {
		t.Fatalf("a question to others: %q asked=%v", v.Facts.State, v.Row.Asked)
	}
	v.Asks = []askView{{State: askOpen}, {State: askOpen, ToMe: true}}
	if v.markAsked(); v.Facts.State != "Needs you" || v.Row.glyph() != "needs" {
		t.Fatalf("a question to me: %q %q", v.Facts.State, v.Row.glyph())
	}
}
