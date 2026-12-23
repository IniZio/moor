package domain

import (
	"encoding/json"
	"slices"
	"time"
)

// ReasonWaitsForStarted is why a running task moved to waiting for the tasks it started. Its state row says so, so that
// time is told from a wait for a person.
const ReasonWaitsForStarted = "waiting for the tasks it started"

// ArmTask is a task of an arm with how deep it sits in the tree of who started whom: 0 for the arm's first task.
type ArmTask struct {
	Task
	Depth int
}

// ArmTree orders the tasks of one arm as the tree of who started whom. The arm's first task, the one whose id is the arm
// run, comes first at depth 0, or the oldest task when that one is not in tasks. Each started task follows its starter
// one level deeper, the tasks of one starter oldest first. A task whose starter is not in tasks, or that names itself or
// a task that started it, hangs under the first task.
func ArmTree(tasks []Task) []ArmTask {
	if len(tasks) == 0 {
		return nil
	}
	sorted := slices.SortedFunc(slices.Values(tasks), func(a, b Task) int {
		switch {
		case a.MadeBefore(b):
			return -1
		case b.MadeBefore(a):
			return 1
		}
		return 0
	})
	first := sorted[0]
	if i := slices.IndexFunc(sorted, func(t Task) bool { return t.ID == t.ArmRun }); i >= 0 {
		first = sorted[i]
	}
	w := armWalk{under: startedUnder(sorted, first), seen: map[TaskID]bool{}}
	w.visit(first, 0)
	// Tasks that name each other as starters are under no one that is reached: they hang under the first task.
	for _, t := range sorted {
		w.visit(t, 1)
	}
	return w.out
}

// startedUnder groups the tasks other than first by the task that started them, each group oldest first. A task goes
// under first when its starter is not among tasks or is the task itself.
func startedUnder(tasks []Task, first Task) map[TaskID][]Task {
	present := map[TaskID]bool{}
	for _, t := range tasks {
		present[t.ID] = true
	}
	under := map[TaskID][]Task{}
	for _, t := range tasks {
		if t.ID == first.ID {
			continue
		}
		parent, _ := t.StartedByTask()
		if !present[parent] || parent == t.ID {
			parent = first.ID
		}
		under[parent] = append(under[parent], t)
	}
	return under
}

// armWalk walks the tree depth first, each task once.
type armWalk struct {
	under map[TaskID][]Task
	seen  map[TaskID]bool
	out   []ArmTask
}

func (w *armWalk) visit(t Task, depth int) {
	if w.seen[t.ID] {
		return
	}
	w.seen[t.ID] = true
	w.out = append(w.out, ArmTask{Task: t, Depth: depth})
	for _, k := range w.under[t.ID] {
		w.visit(k, depth+1)
	}
}

// Worked is the time a task worked: from its start to its end, less each span it waited for the tasks it started. rows
// are the task's event rows, of which only the state rows are read. The start is the first row that moved the task to
// starting, or created when it has none. A wait still open when the task ended closes at its end. It is false while the
// task has not ended.
func Worked(rows []EventRow, created, ended time.Time) (time.Duration, bool) {
	if ended.IsZero() {
		return 0, false
	}
	began, waits := startAndWaits(rows, created)
	var waited time.Duration
	for _, w := range waits {
		waited += w.within(began, ended)
	}
	return ended.Sub(began) - waited, true
}

// span is a stretch of time; a zero To is one that is still open.
type span struct{ From, To time.Time }

// within is the length of the part of the span that lies between lo and hi.
func (s span) within(lo, hi time.Time) time.Duration {
	from, to := s.From, s.To
	if to.IsZero() || to.After(hi) {
		to = hi
	}
	if from.Before(lo) {
		from = lo
	}
	return max(0, to.Sub(from))
}

// startAndWaits reads the state rows of a task: when it started, created when no row says, and each span it waited for
// the tasks it started. The row after a wait's own ends it, whatever it moved the task to.
func startAndWaits(rows []EventRow, created time.Time) (time.Time, []span) {
	began, started := created, false
	var waits []span
	open := false
	for _, r := range rows {
		var d StateData
		if r.Kind != KindState || json.Unmarshal(r.Data, &d) != nil {
			continue
		}
		if open {
			waits[len(waits)-1].To, open = r.At, false
		}
		switch {
		case d.To == Starting.String() && !started:
			began, started = r.At, true
		case d.To == Waiting.String() && d.Reason == ReasonWaitsForStarted:
			waits, open = append(waits, span{From: r.At}), true
		}
	}
	return began, waits
}
