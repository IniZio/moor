package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/domain"
)

// resumeLine is the line the runner types to a reopened task's agent whose saved session it put back.
const resumeLine = "[desk] This task was reopened after it ended, and your session was put back as it was. Files that were never pushed are gone; the conversation so far is also in " + handoverFile + ". The message that reopened the task follows."

// A task whose session was saved before its containers went, and that a message reopens, starts in a new desk that
// holds the earlier session file byte for byte; the standin finds its id and resumes it, and hears the resume line, then
// the message.
func TestAReopenedTasksAgentResumesItsSavedSessionByteForByte(t *testing.T) {
	l := savingTask(t)
	desk := l.name("desk")
	deskWrite(t, desk, "/desk/page1.html", "<h1>Test added</h1>")
	deskWrite(t, desk, "/desk/script", "wait also add a test\npublish /desk/page1.html Added the test.\n")
	deskWrite(t, desk, "/desk/go", "")
	say := func(text string) {
		b, _ := json.Marshal(map[string]string{"text": text})
		post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	}
	promptHeard(t, desk)
	say("also add a test")
	standinWait(t, desk, 2*time.Minute, "the first run done on its publish", taskIs(t, l.db, l.id, domain.Done))
	id := strings.TrimSpace(deskRead(t, desk, "/share/standin/session"))
	wrote, err := runCmd("docker", "exec", "-u", "2000000000", desk, "sh", "-c", "cat \"$HOME/.standin/sessions/$1.log\"", "sh", id)
	if err != nil || !strings.Contains(wrote, "heard also add a test") {
		t.Fatalf("the standin's session file holds %q, %v", wrote, err)
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
	saved, found, err := l.db.SavedSession(context.Background(), l.id)
	if err != nil || !found {
		t.Fatalf("no saved session: %v", err)
	}

	say("now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, l.db, l.id, domain.Running))
	var heard string
	eventually(t, 2*time.Minute, "the second run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, "now update the docs")
	})
	resumed := deskRead(t, desk, "/desk/resumed.log")
	restored := deskRead(t, desk, "/desk/resumed.session")
	rows := rowsText(t, l)
	t.Logf("run 1 saved %s, %d bytes, at %v", saved.Files[0].Path, saved.Files[0].Size, saved.SavedAt)
	t.Logf("the standin's resume log in the new desk: %q", resumed)
	t.Logf("run 1's session file sha256 %x", sha256.Sum256([]byte(wrote)))
	t.Logf("the session file the standin found at launch, %d bytes, sha256 %x, same as run 1's: %v", len(restored), sha256.Sum256([]byte(restored)), restored == wrote)
	t.Logf("the second run's agent heard:\n%s", heard)
	t.Logf("the event rows of both runs:\n%s", rows)

	checkResumed(t, resumeSeen{resumed: resumed, restored: restored, heard: heard, rows: rows}, id, wrote, saved)
	l.cancel(t)
}

// savingTask is a task on a portal with a bucket, whose sessions are saved, kept 12 s after it ends.
func savingTask(t *testing.T) *lazyTask {
	t.Helper()
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	return newLazyTask(t, lazyOpts{env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret", "PORTAL_KEEP_WINDOW=12s",
	}})
}

// resumeSeen is what the second run's desk and the task's rows showed.
type resumeSeen struct{ resumed, restored, heard, rows string }

func checkResumed(t *testing.T, seen resumeSeen, id, wrote string, saved domain.SavedSession) {
	t.Helper()
	resumed, restored, heard, rows := seen.resumed, seen.restored, seen.heard, seen.rows
	if resumed != "resumed "+id+"\n" {
		t.Errorf("the standin logged %q, want that it resumed %s", resumed, id)
	}
	if restored != wrote {
		t.Errorf("the new desk held %q at launch, want run 1's session file byte for byte, %q", restored, wrote)
	}
	if got, want := strings.TrimSpace(heard), resumeLine+"\n\nnow update the docs"; got != want {
		t.Errorf("the second run's agent heard %q, want the resume line, a blank line, then the message %q", got, want)
	}
	if want := domain.NoteText(domain.PhaseSessionResume, saved.SavedAt.UTC().Format(time.RFC3339)); !strings.Contains(rows, want) || strings.Contains(rows, domain.PhaseSessionNotResumed) {
		t.Errorf("the rows do not note %q alone", want)
	}
}
