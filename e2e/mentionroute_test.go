package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const (
	mentionRepo = "example-org/shop-web"
	mentionPull = "https://github.com/" + mentionRepo + "/pull/90"
)

// answeredMention is what the portal's webhook says to a comment delivery.
type answeredMention struct {
	Outcome   string `json:"outcome"`
	Duplicate bool   `json:"duplicate"`
}

// mentioned has kai, who writes to the repository, comment on the pull request with text, as a delivery that carries
// delivery for an id, and gives the comment's address and what the portal answered.
func mentioned(t *testing.T, fake *githubtest.Fake, pt *portal, delivery string, comment int64, text string) (string, answeredMention) {
	t.Helper()
	sent, err := fake.SendComment(githubtest.Hook{URL: "http://" + pt.addr + "/hooks/github", Secret: hookSecret},
		githubtest.CommentEvent{Repo: mentionRepo, Number: 90, Commenter: "kai", Body: text, CommentID: comment, DeliveryID: delivery})
	must(t, err)
	var got answeredMention
	if sent.Status != http.StatusAccepted || json.Unmarshal([]byte(sent.Reply), &got) != nil {
		t.Fatalf("the webhook answered %d: %s", sent.Status, sent.Reply)
	}
	t.Logf("delivery %s of comment %d answered duplicate=%v outcome=%q", delivery, sent.CommentID, got.Duplicate, got.Outcome)
	return fmt.Sprintf("%s#issuecomment-%d", mentionPull, sent.CommentID), got
}

// mentionRig is a portal, a runner and a task running on a stand-in agent, with a fake GitHub that has kai writing to the
// task's repository and the bot named moor-app.
type mentionRig struct {
	pt     *portal
	fake   *githubtest.Fake
	db     *store.Store
	svc    *task.Service
	prefix string
	id     domain.TaskID
	desk   string
}

func newMentionRig(t *testing.T) *mentionRig {
	t.Helper()
	dockerTest(t)
	dir := t.TempDir()
	fake := githubtest.NewForTest(t)
	fake.AddInstallation("example-org", false, mentionRepo)
	fake.SetApp("moor-app", "Moor App")
	fake.SetPermission(mentionRepo, "kai", "write")
	keyFile, err := githubtest.WriteKey(dir)
	must(t, err)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_KEEP_WINDOW=12s"}}
	pt.start(t)
	prefix := "moormn-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, gitKey)
	pt.saveSettings(t, src.settings(appSettings(fake.URL()), ""), appSecrets(t, keyFile), checkoutSecret)
	runnerBin, keyPath := build(t, dir, "cmd/runner"), filepath.Join(dir, "runner.key")
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), pt.dsn)
	must(t, err)
	t.Cleanup(db.Close)
	svc := task.New(db, clock{}, standinTasks)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: mentionRepo}, Prompt: "Fix the checkout", By: "Mia"})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	// The stand-in agent cannot open a pull request on the fake GitHub, so the task's output row for one is recorded as
	// the proxy records it when a task's gh pr create succeeds.
	_, err = svc.RecordOutput(context.Background(), id, domain.OutputData{Kind: domain.OutputPullRequest, URL: mentionPull, Title: "Fix the checkout"})
	must(t, err)
	return &mentionRig{pt: pt, fake: fake, db: db, svc: svc, prefix: prefix, id: id, desk: prefix + "-" + string(id) + "-desk"}
}

// heardUntil reads the desk's /desk/heard.log until it holds text.
func (r *mentionRig) heardUntil(t *testing.T, text string) string {
	t.Helper()
	var heard string
	eventually(t, 2*time.Minute, "the agent hears "+text, func() bool {
		out, _ := runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		heard = out
		return strings.Contains(out, text)
	})
	t.Logf("/desk/heard.log: %q", heard)
	return heard
}

// A writer's comment that mentions the bot on the pull request a task opened reaches that task's agent once, with who
// wrote it and where, and a redelivery adds nothing. After the task ended and its containers were released, a second
// mention starts it again, and the new agent hears the reopen line, then the mention.
func TestAMentionOnAPullRequestReachesTheAgentOfTheTaskThatOpenedIt(t *testing.T) {
	r := newMentionRig(t)
	const first, second = "@moor-app add a test for the export", "@moor-app now update the docs"
	r.firstMention(t, first)
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/end", nil, nil)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })

	where, got := mentioned(t, r.fake, r.pt, "mention-2", 0, second)
	if want := "passed to task " + string(r.id) + ", which starts again"; got.Outcome != want {
		t.Errorf("the second delivery answered %q, want %q", got.Outcome, want)
	}
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	heard := r.heardUntil(t, second)
	// The reopen line and the held mention are one prompt, a blank line between, so one paste reaches the agent.
	want := reopenLine + "\n\n" + "kai on GitHub wrote at " + where + ":\n\n" + second
	if strings.TrimSpace(heard) != want {
		t.Errorf("the second run's agent heard %q, want the reopen line, a blank line, then the mention: %q", heard, want)
	}
	if got := deskRead(t, r.desk, "/desk/prompt.heard"); got != want {
		t.Errorf("the second run's first paste was %q, want the reopen line and the mention in one paste %q", got, want)
	}
	for _, delivery := range []string{"mention-1", "mention-2"} {
		ev, _, err := r.db.Inbound(context.Background(), "github", delivery)
		must(t, err)
		t.Logf("stored delivery %s: event=%s action=%s outcome=%q", delivery, ev.Event, ev.Action, ev.Outcome)
	}
	logMessageRows(t, r.db, r.id)
	if n := mentionRows(t, r.db, r.id); n != 2 {
		t.Errorf("%d message rows from GitHub in all, want 2", n)
	}
	_, err := r.svc.Cancel(context.Background(), r.id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, r.prefix)) == 0 })
}

// firstMention delivers text twice, as one delivery, and checks the agent hears it once and the second sending adds nothing.
func (r *mentionRig) firstMention(t *testing.T, text string) {
	t.Helper()
	where, got := mentioned(t, r.fake, r.pt, "mention-1", 0, text)
	if got.Duplicate || got.Outcome != "passed to task "+string(r.id) {
		t.Errorf("the first delivery answered %+v, want it passed to task %s", got, r.id)
	}
	heard := r.heardUntil(t, text)
	if line := "kai on GitHub wrote at " + where + ":\n\n" + text; strings.Count(heard, line) != 1 {
		t.Errorf("the agent did not hear the mention once, with who wrote it and where, in %q", heard)
	}
	_, again := mentioned(t, r.fake, r.pt, "mention-1", commentIDOf(t, where), text)
	if !again.Duplicate {
		t.Errorf("the same delivery sent again answered %+v, want a duplicate", again)
	}
	time.Sleep(5 * time.Second)
	if after := deskRead(t, r.desk, "/desk/heard.log"); after != heard {
		t.Errorf("the redelivery added to what the agent heard:\nbefore %q\nafter  %q", heard, after)
	}
	if n := mentionRows(t, r.db, r.id); n != 1 {
		t.Errorf("%d message rows from GitHub after the redelivery, want 1", n)
	}
}

// commentIDOf is the number a comment's address ends in.
func commentIDOf(t *testing.T, where string) int64 {
	t.Helper()
	var id int64
	if _, err := fmt.Sscanf(where[strings.LastIndex(where, "-")+1:], "%d", &id); err != nil {
		t.Fatalf("no comment id in %q: %v", where, err)
	}
	return id
}

// mentionRows counts the task's message rows that were written on GitHub.
func mentionRows(t *testing.T, db *store.Store, id domain.TaskID) int {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	n := 0
	for _, r := range rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil && d.Origin != nil && d.Writer() == "kai on GitHub" {
			n++
		}
	}
	return n
}

// logMessageRows prints each of the task's message rows on one line.
func logMessageRows(t *testing.T, db *store.Store, id domain.TaskID) {
	t.Helper()
	rows, err := db.EventsAfter(context.Background(), id, 0, 1000)
	must(t, err)
	for _, r := range rows {
		var d domain.MessageData
		if r.Kind == domain.KindMessage && json.Unmarshal(r.Data, &d) == nil {
			t.Logf("message row %d: writer=%q held=%q text=%q", r.Seq, d.Writer(), d.Held, d.Text)
		}
	}
}
