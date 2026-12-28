package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/domain"
)

// mentionedOnItsPull is a GitHub mention of the App on pull request 90 of shop-web, which the task opened.
func (w *wakeRig) mentionedOnItsPull() {
	w.t.Helper()
	ctx := context.Background()
	if _, err := w.p.tasks.RecordOutput(ctx, w.id, domain.OutputData{Kind: domain.OutputPullRequest, URL: "https://github.com/oursky/shop-web/pull/90", Title: "Fix the login copy"}); err != nil {
		w.t.Fatal(err)
	}
	c := domain.Comment{
		Repo: slackWeb, Number: 90, ID: 7, AuthorID: 101, Action: domain.CommentCreated, Author: "kai", Surface: "GitHub",
		Text: "@moor-app and the header", Ask: "and the header", Mentions: true, CanWrite: true,
	}
	in := domain.Inbound{Source: github.Source, DeliveryID: "d-line", Event: "issue_comment", Action: "created", Comment: &c}
	if _, err := w.p.events.Receive(ctx, in); err != nil {
		w.t.Fatal(err)
	}
	w.p.status.wait()
}

// A GitHub mention on the pull request a Slack thread's task opened wakes the task that gave up its slot, and the thread
// says at once that it waits for a slot, in the one message, as it does for a line said in the thread.
func TestAGitHubMentionThatWakesAnIdleThreadTaskMovesItsStatusLine(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	w.lineOf()
	w.turnEnds(1)
	w.clock.Advance(domain.ParkAfter)
	w.sweep()
	parked := w.lineOf()
	before := w.updates()
	w.mentionedOnItsPull()
	line := w.lineOf()
	t.Logf("parked: %q", parked)
	t.Logf("after a GitHub mention on its pull request: %q", line)
	if want := statusWith("Idle: its Boxes are stopped, and a reply here starts them again", w.id); parked != want {
		t.Fatalf("parked status %q, want %q", parked, want)
	}
	if want := statusWith("Waiting for a free machine slot to carry on", w.id); line != want || w.posts() != 1 || w.updates() != before+1 {
		t.Errorf("status %q after %d posts and %d edits, want %q by one edit", line, w.posts(), w.updates()-before, want)
	}
}

// A status Slack would not edit twice is old, not missing: the task is told nothing of a missing status, which a mention
// would not post.
func TestAFailedRefreshOfAStatusSaysNothingOfAMissingOne(t *testing.T) {
	t.Parallel()
	w := newWakeRigOn(t, linesRig(t))
	w.lineOf()
	w.turnEnds(1)
	w.clock.Advance(domain.ParkAfter)
	w.sweep()
	parked := w.lineOf()
	w.fake.RateLimitOnce("chat.update", 1)
	w.fake.RateLimitOnce("chat.update", 1)
	w.say(0, "and the header")
	w.p.status.wait()
	w.p.ends.wait()
	notes := strings.Join(slackNotes(t, w.p, w.id), "\n")
	line := w.lineOf()
	t.Logf("two 429s on the edit: status %q, notes %q", line, notes)
	if line != parked {
		t.Fatalf("status %q, want the old %q the failed edits left", line, parked)
	}
	if strings.Contains(notes, "shows no status") || strings.Contains(notes, "post it again") {
		t.Errorf("notes %q, want none that says the status is missing or a mention posts it", notes)
	}
}
