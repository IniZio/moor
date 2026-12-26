package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
)

// issuesWrite is what an installation grants when its App was given Issues: write, which the eyes on a comment in the
// conversation need. The permissions the fake shows by default leave Issues at read.
var issuesWrite = map[string]string{"contents": "write", "pull_requests": "write", "checks": "write", "issues": "write", "metadata": "read"}

// appComments are the conversation comments the App made, oldest first.
func appComments(f *githubtest.Fake) []githubtest.Comment {
	return slices.DeleteFunc(f.Comments(), func(c githubtest.Comment) bool { return c.Author != githubtest.AppLogin })
}

// appLineReplies are the comments the App made on lines of the diff, oldest first.
func appLineReplies(f *githubtest.Fake) []githubtest.ReviewComment {
	return slices.DeleteFunc(f.ReviewComments(), func(c githubtest.ReviewComment) bool { return c.Author != githubtest.AppLogin })
}

// requests counts the requests the fake served with this method and a path that ends as given.
func requests(f *githubtest.Fake, method, suffix string) int {
	n := 0
	for _, c := range f.Calls() {
		if c.Method == method && strings.HasSuffix(c.Path, suffix) {
			n++
		}
	}
	return n
}

// reactionRequests counts the requests that asked for a reaction, whatever the fake answered.
func reactionRequests(f *githubtest.Fake) int { return requests(f, "POST", "/reactions") }

// eyesOn counts the eyes the App put on the comment.
func eyesOn(f *githubtest.Fake, comment int64) int {
	n := 0
	for _, r := range f.Reactions() {
		if r.Comment == comment && r.User == githubtest.AppLogin && r.Content == "eyes" {
			n++
		}
	}
	return n
}

// startScript has the stand-in play script, which ends with a wait no one answers so the task runs on.
func (r *mentionRig) startScript(t *testing.T, script string) {
	t.Helper()
	deskWrite(t, r.desk, "/desk/script", script+held)
	deskWrite(t, r.desk, "/desk/go", "")
}

// answered waits until the stand-in's tool calls have n answers and gives them all.
func (r *mentionRig) answered(t *testing.T, n int) []answer {
	t.Helper()
	var got []answer
	standinWait(t, r.desk, 3*time.Minute, fmt.Sprintf("%d tool answers", n), func() bool {
		got = answers(playOut(t, r.desk))
		return len(got) >= n
	})
	return got
}

// endTurn has the stand-in's terminal report, as a coding agent does, that it worked and stopped. herdr-core counts that
// as a turn and the runner tells the portal, as it does for an agent that ends its turn. The stand-in never does it alone.
func (r *mentionRig) endTurn(t *testing.T) {
	t.Helper()
	const find = `for p in /proc/[0-9]*; do if tr '\0' ' ' <$p/cmdline 2>/dev/null | grep -q standin; then tty=$(readlink $p/fd/0); case $tty in /dev/pts/*) break;; esac; fi; done; ` +
		`printf '\033]7501;state=working\007' >$tty; sleep 1; printf '\033]7501;state=done\007' >$tty`
	if out, err := runCmd("docker", "exec", r.desk, "sh", "-c", find); err != nil {
		t.Fatalf("end the stand-in's turn: %v: %s", err, out)
	}
}

// rowsOf reads the task's rows of one kind, oldest first.
func rowsOf[T any](t *testing.T, db *store.Store, id domain.TaskID, kind domain.EventKind) []T {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 2000)
	must(t, err)
	var got []T
	for _, r := range rows {
		var d T
		if r.Kind == kind && json.Unmarshal(r.Data, &d) == nil {
			got = append(got, d)
		}
	}
	return got
}

// notPosted are why each reply was not posted, as the notes that say so hold it.
func notPosted(t *testing.T, db *store.Store, id domain.TaskID) []string {
	t.Helper()
	var got []string
	for _, n := range rowsOf[domain.NoteData](t, db, id, domain.KindNote) {
		if phase, detail := domain.NotePhase(n.Text); phase == domain.PhaseReplyFailed {
			_, why := domain.ReadReplyFailed(detail)
			got = append(got, why)
		}
	}
	return got
}

// replyRows are the agent's message rows that are replies.
func replyRows(t *testing.T, db *store.Store, id domain.TaskID) []domain.MessageData {
	t.Helper()
	var got []domain.MessageData
	for _, m := range rowsOf[domain.MessageData](t, db, id, domain.KindMessage) {
		if m.Source == domain.SourceReply {
			got = append(got, m)
		}
	}
	return got
}

// logProof prints what the fake GitHub was asked and holds, and the task's rows, for the reader of the test's log.
func logProof(t *testing.T, f *githubtest.Fake, db *store.Store, id domain.TaskID) {
	t.Helper()
	var b strings.Builder
	for _, c := range f.Calls() {
		if strings.HasPrefix(c.Path, "/repos/"+mentionRepo+"/") {
			fmt.Fprintf(&b, "  %s %s\n", c.Method, strings.TrimPrefix(c.Path, "/repos/"+mentionRepo))
		}
	}
	t.Logf("requests the fake GitHub served on %s:\n%s", mentionRepo, b.String())
	for _, c := range f.Comments() {
		t.Logf("conversation comment %d by %s:\n%s", c.ID, c.Author, c.Body)
	}
	for _, c := range f.ReviewComments() {
		t.Logf("line comment %d by %s on %s:%d in reply to %d:\n%s", c.ID, c.Author, c.Path, c.Line, c.InReplyTo, c.Body)
	}
	for _, r := range f.Reactions() {
		t.Logf("reaction %s by %s on comment %d (on a line: %v)", r.Content, r.User, r.Comment, r.OnReview)
	}
	rows, err := db.EventsAfter(context.Background(), id, 0, 2000)
	must(t, err)
	for _, r := range rows {
		if r.Kind == domain.KindMessage || r.Kind == domain.KindError || r.Kind == domain.KindPublished || r.Kind == domain.KindNote {
			t.Logf("task row %d %s: %s", r.Seq, r.Kind, strings.TrimSpace(string(r.Data)))
		}
	}
}
