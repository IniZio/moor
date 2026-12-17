package web

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// countedTasks answers a task list from a table of outputs and counts the lists it was asked for.
type countedTasks struct {
	TaskReader
	calls *int
	by    map[domain.TaskID][]domain.Output
}

func (c countedTasks) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	*c.calls++
	var out domain.TaskList
	for _, id := range f.IDs {
		out.Items = append(out.Items, domain.TaskListing{Task: domain.Task{ID: id}, Outputs: c.by[id]})
	}
	return out, nil
}

func TestTheCardsOfEndedTasksReadTheirOutputsInOneList(t *testing.T) {
	calls := 0
	pr := domain.Output{OutputData: domain.OutputData{Kind: domain.OutputPullRequest, URL: "https://github.com/example-org/shop-web/pull/7"}}
	s := &server{deps: Deps{Now: time.Now, Tasks: countedTasks{calls: &calls, by: map[domain.TaskID][]domain.Output{"1": {pr}, "3": {pr}}}}}
	var box domain.Inbox
	for _, id := range []domain.TaskID{"1", "2", "3"} {
		box.Waiting = append(box.Waiting, domain.InboxItem{Kind: domain.InboxDone, Task: domain.Task{ID: id, State: domain.Done}})
	}
	box.Waiting = append(box.Waiting, domain.InboxItem{Kind: domain.InboxQuestion, Task: domain.Task{ID: "4"}, Ask: &domain.Ask{ID: 1}})
	cards := s.cardsOf(context.Background(), box, nil)
	if calls != 1 {
		t.Fatalf("the cards read outputs in %d lists, want one for all of them", calls)
	}
	if len(cards[0].Chips) != 1 || len(cards[1].Chips) != 0 || len(cards[2].Chips) != 1 || len(cards[3].Chips) != 0 {
		t.Fatalf("chips per card = %v %v %v %v", cards[0].Chips, cards[1].Chips, cards[2].Chips, cards[3].Chips)
	}
}

// readCounted answers the version and word reads a card could make of its task, and counts the version reads.
type readCounted struct {
	countedTasks
	versions *int
}

func (r readCounted) Versions(context.Context, domain.TaskID) ([]domain.ResultVersion, error) {
	*r.versions++
	return []domain.ResultVersion{{N: 1, Summary: "| Case | Result |\n|---|---|\n| a | Looks off |\n"}}, nil
}

type wordsOnly struct{ Results }

func (wordsOnly) ResultWords(context.Context, domain.TaskID) (domain.ResultWords, error) {
	return nil, nil
}

// raisedTasks lists each task with a published page whose counts line was made when it was published.
type raisedTasks struct{ readCounted }

func (r raisedTasks) ListTasks(_ context.Context, f domain.TaskFilter) (domain.TaskList, error) {
	var out domain.TaskList
	for _, id := range f.IDs {
		out.Items = append(out.Items, domain.TaskListing{Task: domain.Task{ID: id}, Page: 1, Raised: "1 Looks off"})
	}
	return out, nil
}

func TestTheCardsOfEndedTasksCountTheirRaisedRowsWithoutReadingAnyReport(t *testing.T) {
	calls, versions := 0, 0
	tasks := raisedTasks{readCounted{countedTasks: countedTasks{calls: &calls}, versions: &versions}}
	s := &server{deps: Deps{Now: time.Now, Tasks: tasks, Results: wordsOnly{}}}
	var box domain.Inbox
	for i := range 50 {
		box.Waiting = append(box.Waiting, domain.InboxItem{Kind: domain.InboxDone, Task: domain.Task{ID: domain.TaskID(strconv.Itoa(i)), State: domain.Done}})
	}
	cards := s.cardsOf(context.Background(), box, nil)
	if versions != 0 {
		t.Fatalf("drawing %d cards read versions %d times, want none", len(cards), versions)
	}
	for _, c := range cards {
		if c.What != "1 Looks off" {
			t.Fatalf("card %s says %q, want the counts line made at publish", c.TaskID, c.What)
		}
	}
}
