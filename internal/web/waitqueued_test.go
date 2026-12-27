package web

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestAWaitBehindAQueuedTaskNamesItAndHowManySlotsItWaitsFor(t *testing.T) {
	wantBehind(t, 2, "It is ahead in the queue and waits for 2 free slots.")
	wantBehind(t, 1, "It is ahead in the queue and waits for a free slot.")
}

func TestAWaitBehindSeveralQueuedTasksNamesEachAndSaysTheyWereQueuedFirst(t *testing.T) {
	v := waitViewOf(domain.Wait{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"2039", "2041"}, First: domain.QueuedTask{ID: "2039", Slots: 2}})
	if want := "Queued behind #2039, #2041. They are ahead in the queue."; v == nil || v.Line() != want || !reflect.DeepEqual(v.Tasks, []string{"2039", "2041"}) {
		t.Fatalf("wait = %+v, want the line %q", v, want)
	}
	if got := waitTag(v); got != "queued behind #2039, #2041" {
		t.Errorf("tag %q", got)
	}
}

// wantBehind checks the card, the JSON line and the tag of a wait behind task 2039, which holds slots slots.
func wantBehind(t *testing.T, slots int, more string) {
	t.Helper()
	v := waitViewOf(domain.Wait{Kind: domain.WaitBehindQueued, Tasks: []domain.TaskID{"2039"}, First: domain.QueuedTask{ID: "2039", Slots: slots}})
	if v == nil || v.Waits != "Queued behind #2039." || v.Head != "Queued behind" || !reflect.DeepEqual(v.Tasks, []string{"2039"}) || v.More != more {
		t.Fatalf("%d slots: wait = %+v", slots, v)
	}
	j := jsonWaitingOf(v)
	if want := "Queued behind #2039. " + more; v.Line() != want || j.Text != want {
		t.Errorf("%d slots: line %q, JSON %q, want %q", slots, v.Line(), j.Text, want)
	}
	if j.Reason != "behind_queued" || !reflect.DeepEqual(j.Tasks, []string{"2039"}) {
		t.Errorf("%d slots: JSON %+v", slots, j)
	}
	if got := waitTag(v); got != "queued behind #2039" {
		t.Errorf("%d slots: tag %q", slots, got)
	}
	wantCard(t, v, "Queued behind <a", `href="/tasks/2039">#2039</a>.`, more)
}

// wantCard checks that the wait card of v holds each of wants.
func wantCard(t *testing.T, v *waitView, wants ...string) {
	t.Helper()
	var html strings.Builder
	if err := runBody(runView{WaitsFor: v}, "result").Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	for _, want := range wants {
		if !strings.Contains(html.String(), want) {
			t.Errorf("the card lacks %q: %s", want, html.String())
		}
	}
}

// queuedMachines is one linked machine of 3 slots that 2 are held on, and a queue, as the machine service reads them. It counts its reads.
type queuedMachines struct {
	noMachines
	queue        []domain.QueuedTask
	machineReads *int
	queueReads   *int
}

func (q queuedMachines) machines() []domain.Machine {
	return []domain.Machine{stored("m1", "", domain.Room{Slots: 3, Free: 1, Holders: []domain.TaskID{"18"}})}
}

func (q queuedMachines) Machines(context.Context) ([]domain.Machine, error) {
	*q.machineReads++
	return q.machines(), nil
}

func (q queuedMachines) Queue(context.Context) ([]domain.QueuedTask, error) {
	*q.queueReads++
	return q.queue, nil
}

func TestAListOfQueuedTasksReadsTheMachinesAndTheQueueOnceAndTagsEachRow(t *testing.T) {
	first, second := queuedHolding(2), queuedHolding(1)
	first.ID, second.ID = "19", "20"
	var machines, queue int
	m := queuedMachines{queue: []domain.QueuedTask{{ID: "19", Slots: 2}, {ID: "20", Slots: 1}}, machineReads: &machines, queueReads: &queue}
	s := &server{deps: Deps{Tasks: placedTasks{tasks: map[domain.TaskID]domain.Task{"19": first, "20": second}}, Machines: m}}

	rows := make([]rowView, 2)
	s.markWaits(context.Background(), []domain.TaskListing{{Task: first}, {Task: second}}, rows)
	if rows[0].Wait != "queued for 2 free slots" || rows[1].Wait != "queued behind #19" {
		t.Errorf("row tags %q and %q, want the first for 2 free slots and the second behind #19", rows[0].Wait, rows[1].Wait)
	}
	if machines != 1 || queue != 1 {
		t.Errorf("the list read the machines %d times and the queue %d times, want once each", machines, queue)
	}

	v := s.waitsFor(context.Background(), second)
	if v == nil || v.Kind != domain.WaitBehindQueued || v.Line() != "Queued behind #19. It is ahead in the queue and waits for 2 free slots." {
		t.Errorf("the page says %+v", v)
	}
	if v := s.waitsFor(context.Background(), first); v == nil || v.Kind != domain.WaitSlotsTaken || v.Waits != "Queued for 2 free slots." {
		t.Errorf("the task that goes first says %+v, want it waits for 2 free slots", v)
	}
}
