package domain

import (
	"errors"
	"testing"
	"time"
)

func TestANamedTaskNeedsATitleAndKeepsItTrimmed(t *testing.T) {
	at := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	if _, err := (NamedTask{}).Named("  \n", "ask", at); !errors.Is(err, ErrBadNamedTask) {
		t.Fatalf("a blank title gave %v, want ErrBadNamedTask", err)
	}
	got, err := (NamedTask{}).Named("  Fix the login  ", " the button sticks ", at)
	if err != nil || got.Title != "Fix the login" || got.Ask != "the button sticks" || !got.NamedAt.Equal(at) || got.Done() {
		t.Fatalf("named %+v, %v", got, err)
	}
}

func TestFinishingANamedTaskNeedsAResultAndKeepsTheFirstDoneTime(t *testing.T) {
	first := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	open, _ := (NamedTask{Number: 1}).Named("Fix", "", first)
	if _, err := open.Finished(" ", "", first); !errors.Is(err, ErrBadNamedTask) {
		t.Fatalf("a blank result gave %v, want ErrBadNamedTask", err)
	}
	done, err := open.Finished("fixed", "https://x/1", first.Add(time.Hour))
	if err != nil || !done.Done() || done.Result != "fixed" || done.Output != "https://x/1" {
		t.Fatalf("finished %+v, %v", done, err)
	}
	again, _ := done.Finished("fixed for good", "", first.Add(2*time.Hour))
	if !again.DoneAt.Equal(done.DoneAt) || again.Result != "fixed for good" {
		t.Fatalf("finished twice %+v, want the first done time and the new result", again)
	}
}

func TestNamingADoneTaskAgainReopensItAndKeepsWhenItWasNamed(t *testing.T) {
	first := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	done, _ := (NamedTask{Number: 1}).Named("Fix", "a", first)
	done, _ = done.Finished("fixed", "out", first.Add(time.Hour))
	got, err := done.Named("Fix it all", "a, b", first.Add(2*time.Hour))
	if err != nil || got.Done() || got.Result != "" || got.Output != "" || !got.NamedAt.Equal(first) || got.Title != "Fix it all" || got.Ask != "a, b" {
		t.Fatalf("named again %+v, %v", got, err)
	}
}

func TestAThreadParksAtItsTurnsEndOnlyWhenItNamedWorkAndFinishedAllOfIt(t *testing.T) {
	at := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	open := NamedTask{Number: 1, Title: "Fix", NamedAt: at}
	done := NamedTask{Number: 2, Title: "Add", NamedAt: at, DoneAt: at, Result: "ok"}
	thread, plain := Task{InThread: true}, Task{}
	for _, c := range []struct {
		name  string
		task  Task
		named []NamedTask
		want  bool
	}{
		{"a thread that named nothing", thread, nil, false},
		{"a thread with an open task", thread, []NamedTask{open, done}, false},
		{"a thread with every task done", thread, []NamedTask{done}, true},
		{"a task outside a thread", plain, []NamedTask{done}, false},
	} {
		if got := ParksAtTurnEnd(c.task, c.named); got != c.want {
			t.Errorf("%s: ParksAtTurnEnd = %v, want %v", c.name, got, c.want)
		}
	}
}
