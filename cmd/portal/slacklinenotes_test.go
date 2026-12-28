package main

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// notesWith counts the task's notes that hold words.
func notesWith(t *testing.T, w *wakeRig, words string) int {
	t.Helper()
	n := 0
	for _, note := range slackNotes(t, w.p, w.id) {
		if strings.Contains(note, words) {
			n++
		}
	}
	return n
}

// An end Slack would not edit leaves the line as it was, and the task says so and no more: a mention afterwards reopens
// the task and edits the one message to where it is now, never to how it ended, so the note names no mention.
func TestAFailedEditAtATasksEndSaysTheLineStillShowsTheEarlierState(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	w.publish()
	w.turnEnds(1)
	before := w.lineOf()
	w.fake.RateLimitOnce("chat.update", 60)
	if _, err := w.p.tasks.End(t.Context(), w.id); err != nil {
		t.Fatal(err)
	}
	ended := w.lineOf()
	notes := strings.Join(slackNotes(t, w.p, w.id), "\n")
	t.Logf("an edit at the end Slack rate limited: status %q, notes %q", ended, notes)
	if ended != before {
		t.Fatalf("status %q, want the earlier %q the failed edit left", ended, before)
	}
	want := "The Slack status does not say how the task ended, as Slack asked moor to wait 60 seconds before posting again. It still shows the task as it was before it ended."
	if !strings.Contains(notes, want) || strings.Contains(notes, "Mention moor") {
		t.Errorf("notes %q, want %q and no word of a mention", notes, want)
	}
	posts := w.posts()
	w.say(0, "and the footer")
	w.turnStarts()
	line := w.lineOf()
	t.Logf("a mention after it reopens the task: status %q after %d more posts", line, w.posts()-posts)
	if want := statusWith("Running", w.id); w.posts() != posts || line != want {
		t.Errorf("status %q after %d more posts, want %q by an edit of the one message", line, w.posts()-posts, want)
	}
}

// A thread moor cannot post in tells its task once that it shows no status, however many times its line changes and
// moor tries again: the note is kept in the store, so another replica's try tells nothing more either.
func TestAThreadMoorCannotPostInSaysItShowsNoStatusOnce(t *testing.T) {
	t.Parallel()
	r := linesRig(t)
	for range 6 {
		r.fake.FailOnce("chat.postMessage", "not_in_channel")
	}
	w := newWakeRigOn(t, r)
	for turn := range int64(2) {
		w.turnEnds(turn + 1)
		w.clock.Advance(domain.ParkAfter)
		w.sweep()
		w.say(0, "and the header")
		w.p.status.wait()
		w.report(task.Report{Kind: task.SlotBack, Run: 1, Runner: "r1"})
	}
	w.p.status.wait()
	other := r.replica(nil)
	other.status.Refresh(t.Context(), threadKey(shopChan, w.root), w.id)
	other.status.wait()
	n := notesWith(t, w, "The Slack thread shows no status")
	t.Logf("%d chat.postMessage refused, %d notes say the thread shows no status: %q", w.posts(), n, slackNotes(t, w.p, w.id))
	if w.posts() < 3 || n != 1 {
		t.Errorf("%d posts tried, %d notes, want each try made and the one note", w.posts(), n)
	}
}
