package web

import (
	"context"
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
