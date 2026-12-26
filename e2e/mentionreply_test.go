package e2e

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// replyOf matches the App's comment in reply to the mention at line: the marker, a link to the mention for a comment in
// the conversation, then the agent's text, which textPattern matches.
func replyOf(line, where, textPattern string) *regexp.Regexp {
	return regexp.MustCompile("^<!-- moor:reply-" + regexp.QuoteMeta(line) + " -->\n" + "In reply to \\[kai's comment\\]\\(" + regexp.QuoteMeta(where) + "\\):\n\n" + textPattern + "$")
}

// lineOf is the id of the mention's message row, which names its reply.
func (r *mentionRig) lineOf(t *testing.T, text string) string {
	t.Helper()
	for _, m := range rowsOf[domain.MessageData](t, r.db, r.id, domain.KindMessage) {
		if m.Role == domain.RolePerson && m.Origin != nil && strings.Contains(m.Text, text) {
			return m.ID
		}
	}
	t.Fatalf("no mention row holds %q", text)
	return ""
}

// ask has kai mention the App in the conversation of the pull request and waits until the agent has heard it.
func (r *mentionRig) ask(t *testing.T, delivery, text string) string {
	t.Helper()
	where, got := mentioned(t, r.fake, r.pt, delivery, 0, text)
	if got.Duplicate || got.Outcome != "passed to task "+string(r.id) {
		t.Fatalf("delivery %s answered %+v, want it passed to task %s", delivery, got, r.id)
	}
	r.heardUntil(t, text)
	return where
}

// askOnALine has kai mention the App in a comment on a line of the diff and gives the comment's id.
func (r *mentionRig) askOnALine(t *testing.T, delivery, text string) int64 {
	t.Helper()
	sent, err := r.fake.SendComment(githubtest.Hook{URL: "http://" + r.pt.addr + "/hooks/github", Secret: hookSecret},
		githubtest.CommentEvent{Repo: mentionRepo, Number: 90, Commenter: "kai", Body: text, Path: "internal/export.go", Line: 7, DeliveryID: delivery})
	must(t, err)
	if sent.Status != http.StatusAccepted {
		t.Fatalf("the webhook answered %d: %s", sent.Status, sent.Reply)
	}
	r.heardUntil(t, text)
	return sent.CommentID
}

// heardThenGate is the script's wait for a mention, then for the gate its test opens once the portal has noted the line as typed. An
// agent reads a line before it calls a tool, but the stand-in calls at once, ahead of that note.
func heardThenGate(delivery, key string) string {
	return "wait @moor-app " + key + "\nwait go-" + delivery + " now\n"
}

// release opens the gate of the mention that holds text when the portal has noted its line as typed.
func (r *mentionRig) release(t *testing.T, delivery, text string) {
	t.Helper()
	line := r.lineOf(t, text)
	eventually(t, time.Minute, "the line of "+text+" noted as typed", func() bool {
		for _, n := range rowsOf[domain.NoteData](t, r.db, r.id, domain.KindNote) {
			if n.Text == "line out: "+line {
				return true
			}
		}
		return false
	})
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/input", map[string]string{"text": "go-" + delivery + " now"}, nil)
}

func (r *mentionRig) cancelAndClean(t *testing.T) {
	t.Helper()
	_, err := r.svc.Cancel(t.Context(), r.id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, r.prefix)) == 0 })
}

const exportAnswer = "The export test is [export_test.go](https://example.com/x)."

// A person's comment on the pull request the task opened that mentions the App gets the agent's answer in the same
// thread: a comment led by a link to theirs for one in the conversation, a reply in the thread for one on a line. The
// eyes go on the comment only where the installation lets the App write what the comment is on, and the same delivery
// or the same reply call again adds no comment and no reaction.
func TestTheAgentsReplyLandsUnderTheMentionOnceAndTheEyesAskForWhatTheInstallationGrants(t *testing.T) {
	r := newMentionRig(t)
	t.Cleanup(func() { logProof(t, r.fake, r.db, r.id) })
	r.startScript(t, heardThenGate("reply-1", "q1")+call("reply", map[string]any{"text": exportAnswer})+call("reply", map[string]any{"text": exportAnswer})+
		heardThenGate("reply-2", "q2")+call("reply", map[string]any{"text": "Second answer."})+
		heardThenGate("reply-3", "q3")+call("reply", map[string]any{"text": "Third answer."}))
	r.inTheConversation(t)
	r.withoutIssuesWrite(t)
	r.onALine(t)
	r.cancelAndClean(t)
}

// inTheConversation is (a) and (b): Issues write, one eyes, one comment led by the link, and nothing more for the same
// delivery or the same reply call again.
func (r *mentionRig) inTheConversation(t *testing.T) {
	t.Helper()
	r.fake.Grant(issuesWrite)
	const text = "@moor-app q1 which test covers the export?"
	where := r.ask(t, "reply-1", text)
	r.release(t, "reply-1", "q1")
	got := r.answered(t, 2)
	wantText(t, "the reply tool", got[0], `^Posted on GitHub: http\S+#issuecomment-\d+\n$`)
	wantText(t, "the reply tool called again", got[1], "^Already replied on GitHub: ")
	comments := appComments(r.fake)
	if len(comments) != 1 || !replyOf(r.lineOf(t, "q1"), where, regexp.QuoteMeta(exportAnswer)).MatchString(comments[0].Body) {
		t.Fatalf("the App's comments are %+v, want one led by the marker and the link to %s", comments, where)
	}
	id := commentIDOf(t, where)
	eventually(t, 30*time.Second, "the eyes on the comment", func() bool { return eyesOn(r.fake, id) == 1 })
	_, again := mentioned(t, r.fake, r.pt, "reply-1", id, text)
	time.Sleep(3 * time.Second)
	if n := len(appComments(r.fake)); !again.Duplicate || n != 1 || reactionRequests(r.fake) != 1 || eyesOn(r.fake, id) != 1 {
		t.Errorf("after the same delivery again (duplicate %v) and the reply call again: %d comments and %d reaction requests, want 1 and 1", again.Duplicate, n, reactionRequests(r.fake))
	}
	if n := len(replyRows(t, r.db, r.id)); n != 1 {
		t.Errorf("%d reply rows on the task, want 1", n)
	}
}

// withoutIssuesWrite is (c): an installation that leaves Issues at read is not asked to react, and the reply lands.
func (r *mentionRig) withoutIssuesWrite(t *testing.T) {
	t.Helper()
	r.fake.Grant(nil)
	before := reactionRequests(r.fake)
	where := r.ask(t, "reply-2", "@moor-app q2 and the second one?")
	r.release(t, "reply-2", "q2")
	got := r.answered(t, 3)
	wantText(t, "the reply tool", got[2], "^Posted on GitHub: ")
	time.Sleep(3 * time.Second)
	if n := reactionRequests(r.fake) - before; n != 0 {
		t.Errorf("%d reaction requests on an installation with Issues at read, want none", n)
	}
	comments := appComments(r.fake)
	if len(comments) != 2 || !replyOf(r.lineOf(t, "q2"), where, `Second answer\.`).MatchString(comments[1].Body) {
		t.Errorf("the App's comments are %+v, want a second one for %s", comments, where)
	}
}

// onALine is (d): the reply is in the thread of the line comment, and the eyes there follow Pull requests write.
func (r *mentionRig) onALine(t *testing.T) {
	t.Helper()
	before := reactionRequests(r.fake)
	id := r.askOnALine(t, "reply-3", "@moor-app q3 why this line?")
	r.release(t, "reply-3", "q3")
	got := r.answered(t, 4)
	wantText(t, "the reply tool", got[3], "^Posted on GitHub: .*#discussion_r")
	replies := appLineReplies(r.fake)
	want := "<!-- moor:reply-" + r.lineOf(t, "q3") + " -->\nThird answer."
	if len(replies) != 1 || replies[0].InReplyTo != id || replies[0].Body != want {
		t.Errorf("the App's comments on lines are %+v, want one in reply to %d with %q", replies, id, want)
	}
	if n := len(appComments(r.fake)); n != 2 {
		t.Errorf("%d App comments in the conversation, want the 2 from before and none for a comment on a line", n)
	}
	eventually(t, 30*time.Second, "the eyes on the line comment", func() bool { return reactionRequests(r.fake)-before == 1 })
}

// A reply the agent could not post leaves a row a person reads and the task goes on: the fake answers a post with 500,
// then the reply to a line comment that was deleted with 404, and a post that GitHub kept and answered 500 to is found by
// the retry, which posts nothing more.
func TestAReplyThatFailsLeavesARowAndTheTaskRunsAndARetryPostsOnce(t *testing.T) {
	r := newMentionRig(t)
	t.Cleanup(func() { logProof(t, r.fake, r.db, r.id) })
	r.startScript(t, heardThenGate("fail-1", "f1")+call("reply", map[string]any{"text": "One."})+
		heardThenGate("fail-2", "f2")+call("reply", map[string]any{"text": "Two."})+
		heardThenGate("fail-3", "f3")+call("reply", map[string]any{"text": "Three."})+call("reply", map[string]any{"text": "Three."}))
	r.fake.FailPosts(1)
	r.ask(t, "fail-1", "@moor-app f1 first")
	r.release(t, "fail-1", "f1")
	first := r.answered(t, 1)[0]
	if !first.error || !strings.Contains(first.text, "Not posted: ") {
		t.Errorf("the reply tool answered %q (error %v) to a post that GitHub answered 500, want a refusal that says not posted", first.text, first.error)
	}
	line := r.askOnALine(t, "fail-2", "@moor-app f2 second")
	r.fake.RemoveComment(line)
	r.release(t, "fail-2", "f2")
	second := r.answered(t, 2)[1]
	if !second.error || !strings.Contains(second.text, "404") {
		t.Errorf("the reply tool answered %q (error %v) to a reply under a comment GitHub no longer has, want a refusal that names GitHub's 404", second.text, second.error)
	}
	r.fake.Break(githubtest.Outage{N: 1, Status: http.StatusInternalServerError, Made: true})
	where := r.ask(t, "fail-3", "@moor-app f3 third")
	r.release(t, "fail-3", "f3")
	got := r.answered(t, 4)
	if !got[2].error || got[3].error || !strings.HasPrefix(got[3].text, "Posted on GitHub: ") {
		t.Errorf("the third reply answered %+v then %+v, want a refusal, then the post found and told", got[2], got[3])
	}
	r.wantFailureRows(t, where)
	eventually(t, time.Minute, "the task still running", taskIs(t, r.db, r.id, domain.Running))
	r.cancelAndClean(t)
}

func (r *mentionRig) wantFailureRows(t *testing.T, where string) {
	t.Helper()
	failed := notPosted(t, r.db, r.id)
	const lead = "The reply to kai on GitHub was not posted: "
	if len(failed) != 3 || !strings.HasPrefix(failed[0], lead) || !strings.HasPrefix(failed[1], lead) || !strings.Contains(failed[1], "404") || !strings.HasPrefix(failed[2], lead) {
		t.Errorf("the rows that say a reply was not posted are %q, want three, the second naming GitHub's 404", failed)
	}
	comments := appComments(r.fake)
	if len(comments) != 1 || !replyOf(r.lineOf(t, "f3"), where, `Three\.`).MatchString(comments[0].Body) {
		t.Errorf("the App's comments are %+v, want the one the retry found, for %s", comments, where)
	}
	if rows := replyRows(t, r.db, r.id); len(rows) != 1 || rows[0].ID != "reply-"+r.lineOf(t, "f3") {
		t.Errorf("the reply rows are %+v, want one, kept by the retry", rows)
	}
}

// A turn that ends without a reply posts one line of links to what the turn published, under the newest mention, and a
// turn that published nothing posts nothing.
func TestATurnThatEndsWithoutAReplyPostsLinksToItsOutputsOrNothing(t *testing.T) {
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	r := newMentionRig(t, "PORTAL_BLOBS_ENDPOINT="+bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret")
	t.Cleanup(func() { logProof(t, r.fake, r.db, r.id) })
	if out, err := runCmd("docker", "exec", r.desk, "mkdir", "-p", "/share/cases"); err != nil {
		t.Fatalf("mkdir: %v: %s", err, out)
	}
	deskWrite(t, r.desk, "/share/cases/index.html", "<h1>Cases</h1>")
	r.startScript(t, "wait @moor-app e1\nwait @moor-app e2\n"+call("publish", map[string]any{"path": "/share/cases", "name": "cases", "line": "Cases pass"}))
	r.ask(t, "turn-1", "@moor-app e1 anything to publish?")
	r.endTurn(t)
	eventually(t, time.Minute, "the end of the first turn recorded", func() bool { return r.turnNotes(t) == 1 })
	time.Sleep(5 * time.Second)
	if n, posts := len(appComments(r.fake)), requests(r.fake, "POST", "/issues/90/comments"); n != 0 || posts != 0 {
		t.Errorf("a turn that published nothing left %d App comments and %d post requests, want none", n, posts)
	}
	where := r.ask(t, "turn-2", "@moor-app e2 publish the cases")
	eventually(t, time.Minute, "the output published", func() bool { return len(rowsOf[domain.PublishedData](t, r.db, r.id, domain.KindPublished)) == 1 })
	r.endTurn(t)
	eventually(t, time.Minute, "the one line of links", func() bool { return len(appComments(r.fake)) == 1 })
	time.Sleep(3 * time.Second)
	comments := appComments(r.fake)
	if len(comments) != 1 || !replyOf(r.lineOf(t, "e2"), where, `\[cases v1\]\(http\S+\)`).MatchString(comments[0].Body) {
		t.Errorf("the App's comments are %+v, want one that holds only the link to the output", comments)
	}
	eventually(t, 3*time.Minute, "the task done and its containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
}

// turnNotes counts the notes of an agent's turn that ended.
func (r *mentionRig) turnNotes(t *testing.T) int {
	t.Helper()
	n := 0
	for _, note := range rowsOf[domain.NoteData](t, r.db, r.id, domain.KindNote) {
		if phase, _ := domain.NotePhase(note.Text); phase == domain.PhaseTurn {
			n++
		}
	}
	return n
}
