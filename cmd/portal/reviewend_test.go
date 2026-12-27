package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

func (s *fakeSessions) idle(task string) chan int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idles == nil {
		s.idles = map[string]chan int64{}
	}
	c := s.idles[task]
	if c == nil {
		c = make(chan int64, 1)
		s.idles[task] = c
	}
	return c
}

// endTurn has the agent end its turn number n, so the next typed line starts another.
func (s *fakeSessions) endTurn(task string, n int64) {
	s.mu.Lock()
	delete(s.working, task)
	s.mu.Unlock()
	s.idle(task) <- n
}

// doneRows counts the task's state rows that end in done.
func doneRows(t *testing.T, db *store.Store, id domain.TaskID) int {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		var d domain.StateData
		if r.Kind == domain.KindState && json.Unmarshal(r.Data, &d) == nil && d.To == domain.Done.String() {
			n++
		}
	}
	return n
}

// A deploy replaces the replica that holds the machine's link just as the agent's review turn ends with no new
// version. The replica that takes the link next ends the task: drained, as SIGTERM does, or cut with no drain.
func TestAReviewTurnThatEndsWhileItsReplicaStopsStillEndsTheTask(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(r *replica){
		"drained": func(r *replica) { r.stop() },
		"cut":     func(r *replica) { _ = r.srv.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reviewEndAcrossStop(t, stop)
		})
	}
}

func reviewEndAcrossStop(t *testing.T, stop func(r *replica)) {
	t.Helper()
	dsn := pgtest.SchemaDSN(t)
	linked, other := startReplica(t, dsn, "127.0.0.1:0"), startReplica(t, dsn, "127.0.0.1:0")
	linked.withRepos()
	m := enrol(t, linked, "host-a")
	m.run(t, linked.addr)
	eventually(t, "the machine linked", func() bool { return linked.machines("Mia")[m.id].State == "linked" })
	svc, db := linked.tasks()
	tid, err := db.NextTaskID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartByPerson(context.Background(), task.StartInput{ID: tid, Repo: shopWeb, Prompt: "Audit the dependencies", ReviewPrompt: "check it", By: "Mia"}); err != nil {
		t.Fatal(err)
	}
	id := string(tid)
	eventually(t, "the task running", stateIs(t, db, tid, domain.Running))
	other.do(publishReq(id, other.taskToken(id), "k1", "No vulnerable packages.", "<p>1</p>")).has(t, http.StatusOK)
	eventually(t, "the review turn started", func() bool { return len(notesOf(t, other, tid, domain.PhaseReviewStarted)) == 1 })

	m.sessions.endTurn(id, 1)
	addr := linked.addr
	stop(linked)
	again := startReplica(t, dsn, addr)
	eventually(t, "the runner linked again", func() bool { return again.machines("Mia")[m.id].State == "linked" })
	eventually(t, "the review turn's end noted", func() bool { return len(notesOf(t, again, tid, domain.PhaseTurn)) == 1 })
	eventually(t, "the task done", stateIs(t, db, tid, domain.Done))
	if n := doneRows(t, db, tid); n != 1 {
		t.Fatalf("%d state rows to done, want one", n)
	}
}
