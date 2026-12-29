package main

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// watchOf is the Watch link a status of task id carries: the task's Screen tab.
func watchOf(id domain.TaskID) string {
	return "<https://moor.test/tasks/" + string(id) + "/screen|Watch>"
}

// watched is a status line with the link to the task's Screen tab before the link to the task.
func watched(line string, id domain.TaskID) string {
	return strings.Replace(line, "<https://moor.test/tasks/"+string(id)+"|", watchOf(id)+" · <https://moor.test/tasks/"+string(id)+"|", 1)
}

// A task that has not started yet links its Screen tab, which says it is not connected, and a running one that has a Box
// links it once the Box is reported, in the edit that follows.
func TestAThreadsStatusLinksTheScreenWhileTheTaskHasABoxOrHasNotStarted(t *testing.T) {
	t.Parallel()
	r := linesRig(t)
	w := newWakeRigOn(t, r)
	first := w.fake.CallsTo("chat.postMessage")[0].Str("text")
	if want := watched(statusWith("Waiting for a free machine slot", w.id), w.id); first != want {
		t.Errorf("first post %q, want %q", first, want)
	}
	w.report(task.Report{Kind: task.BoxMoved, Run: 1, Runner: "r1", Box: domain.BoxStarting, BoxName: domain.MainBox})
	line := w.lineOf()
	t.Logf("a Box starts: %q", line)
	if want := watched(statusWith("Running", w.id), w.id); line != want {
		t.Errorf("with a Box: status %q, want the running line with %q before Open in moor", line, watchOf(w.id))
	}
}

// A live task with no Box row has no Screen tab, so its status has no link to it, and neither has one that ended.
func TestAThreadsStatusHasNoWatchWithoutABoxOrOnceTheTaskEnded(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	line := w.lineOf()
	t.Logf("running, no Box row: %q", line)
	if strings.Contains(line, "Watch") {
		t.Errorf("a running task with no Box has the status %q, want no Watch", line)
	}
	w.report(task.Report{Kind: task.BoxMoved, Run: 1, Runner: "r1", Box: domain.BoxStarting, BoxName: domain.MainBox})
	if got := w.lineOf(); !strings.Contains(got, "|Watch>") {
		t.Fatalf("with a Box: status %q, want Watch", got)
	}
	w.done()
	ended := w.lineOf()
	t.Logf("ended: %q", ended)
	if strings.Contains(ended, "Watch") {
		t.Errorf("an ended task has the status %q, want no Watch", ended)
	}
}
