package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/domain"
)

type sessionRun struct {
	*lazyTask
	desk    string
	backend gofakes3.Backend
	say     func(string)
}

func startSessionRun(t *testing.T) sessionRun {
	t.Helper()
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	l := newLazyTask(t, lazyOpts{env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret", "PORTAL_KEEP_WINDOW=12s",
	}})
	r := sessionRun{lazyTask: l, desk: l.name("desk"), backend: backend}
	r.say = func(text string) {
		b, _ := json.Marshal(map[string]string{"text": text})
		post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	}
	return r
}

func (r sessionRun) play(t *testing.T, script, page string) {
	t.Helper()
	deskWrite(t, r.desk, "/desk/page.html", page)
	deskWrite(t, r.desk, "/desk/script", script)
	deskWrite(t, r.desk, "/desk/go", "")
}

func (r sessionRun) blob(t *testing.T, key string) (string, error) {
	t.Helper()
	obj, err := r.backend.GetObject("moor", key, nil)
	if err != nil {
		return "", fmt.Errorf("get %s: %w", key, err)
	}
	defer func() { _ = obj.Contents.Close() }()
	b, err := io.ReadAll(obj.Contents)
	must(t, err)
	return string(b), nil
}

func (r sessionRun) sessionKeys(t *testing.T) []string {
	t.Helper()
	list, err := r.backend.ListBucket("moor", &gofakes3.Prefix{HasPrefix: true, Prefix: "sessions/"}, gofakes3.ListBucketPage{})
	must(t, err)
	var keys []string
	for _, c := range list.Contents {
		keys = append(keys, c.Key)
	}
	return keys
}

func (r sessionRun) sessionNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, row := range r.rows(t, domain.KindNote) {
		var n domain.NoteData
		must(t, json.Unmarshal(row.Data, &n))
		if phase, _ := domain.NotePhase(n.Text); phase == domain.PhaseSessionNotSaved {
			out = append(out, n.Text)
		}
	}
	return out
}

// A task's agent session is saved when it ends, put back byte for byte in the new desk a message reopens it in, saved
// again over the first by the second run, and a saved file the bucket no longer holds is a download that fails: the
// third run still starts, on the summary the page's text gives, nothing of the session is put in its desk, and one row
// says why.
func TestAnEndedTasksSessionIsSavedPutBackOnReopenSavedAgainAndAGoneFileFallsBackToTheSummary(t *testing.T) {
	r := startSessionRun(t)
	r.play(t, "wait also add a test\npublish /desk/page.html Done.\n", "<h1>Test added</h1>")
	promptHeard(t, r.desk)
	r.say("also add a test")
	standinWait(t, r.desk, 2*time.Minute, "the first run done", taskIs(t, r.db, r.id, domain.Done))
	id := strings.TrimSpace(deskRead(t, r.desk, "/share/standin/session"))
	wrote, err := runCmd("docker", "exec", "-u", "2000000000", r.desk, "sh", "-c", "cat \"$HOME/.standin/sessions/$1.log\"", "sh", id)
	if err != nil || !strings.Contains(wrote, "heard also add a test") {
		t.Fatalf("the standin's session file holds %q, %v", wrote, err)
	}
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, "the first run's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
	first, found, err := r.db.SavedSession(context.Background(), r.id)
	path := "sessions/" + id + ".log"
	if err != nil || !found || first.Harness != "standin" || first.Run != 1 || len(first.Files) != 1 || first.Files[0].Path != path || first.Files[0].Size != int64(len(wrote)) {
		t.Fatalf("the first save is %+v (found %v, %v), want %s of %d bytes of run 1", first, found, err, path, len(wrote))
	}
	firstKey := domain.SessionBlobKey(r.id, first.Files[0].Sum)
	firstBytes, err := r.blob(t, firstKey)
	must(t, err)
	if firstBytes != wrote {
		t.Fatalf("the blob store holds %q, want the bytes the standin wrote, %q", firstBytes, wrote)
	}

	r.say("now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	var heard string
	eventually(t, 2*time.Minute, "the second run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, "now update the docs")
	})
	checkResumed(t, resumeSeen{
		resumed: deskRead(t, r.desk, "/desk/resumed.log"), restored: deskRead(t, r.desk, "/desk/resumed.session"), heard: heard, rows: rowsText(t, r.lazyTask),
	}, id, wrote, first)
	r.play(t, "publish /desk/page.html Done.\n", "<h1>Docs updated</h1>")
	eventually(t, 3*time.Minute, "the second run's session saved", func() bool {
		got, found, err := r.db.SavedSession(context.Background(), r.id)
		return err == nil && found && got.Run == 2
	})
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, "the second run's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
	second, _, err := r.db.SavedSession(context.Background(), r.id)
	must(t, err)
	if len(second.Files) != 1 {
		t.Fatalf("the second save is %+v, want one file", second)
	}
	secondKey := domain.SessionBlobKey(r.id, second.Files[0].Sum)
	secondBytes, err := r.blob(t, secondKey)
	must(t, err)
	if !strings.HasPrefix(secondBytes, firstBytes) || !strings.Contains(secondBytes, "heard "+resumeLine) {
		t.Errorf("the second blob holds %q, want the first run's session put back, then what the second run's agent heard", secondBytes)
	}
	if keys := r.sessionKeys(t); !slices.Equal(keys, slices.Sorted(slices.Values([]string{firstKey, secondKey}))) {
		t.Errorf("the blob store holds %v under sessions/, want the first save's key left for the sweep and the second's", keys)
	}
	if held, err := r.blob(t, firstKey); err != nil || held != firstBytes {
		t.Errorf("the first save's key holds %q, %v, want its own bytes untouched", held, err)
	}
	if !second.SavedAt.After(first.SavedAt) {
		t.Errorf("the record's time did not move: %v then %v", first.SavedAt, second.SavedAt)
	}
	t.Logf("first save: run %d, %s, %d bytes at %v\n%s", first.Run, firstKey, len(firstBytes), first.SavedAt, firstBytes)
	t.Logf("second save: run %d, %s, %d bytes at %v\n%s", second.Run, secondKey, len(secondBytes), second.SavedAt, secondBytes)

	_, err = r.backend.DeleteObject("moor", secondKey)
	must(t, err)
	r.say("and the license")
	eventually(t, 3*time.Minute, "the third run running", taskIs(t, r.db, r.id, domain.Running))
	eventually(t, 2*time.Minute, "the third run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, "and the license")
	})
	rows := rowsText(t, r.lazyTask)
	t.Logf("the third run's agent heard:\n%s", heard)
	t.Logf("the event rows:\n%s", rows)
	if got, want := strings.TrimSpace(heard), reopenLine+"\n\nand the license"; got != want {
		t.Errorf("the third run's agent heard %q, want the summary's reopen line, a blank line, then the message", got)
	}
	if why := domain.NoteText(domain.PhaseSessionNotResumed, domain.UnresumedWords("standin", "its saved files could not be fetched")); !strings.Contains(rows, why) {
		t.Errorf("the rows do not say %q", why)
	}
	if out, err := runCmd("docker", "exec", r.desk, "test", "-e", "/desk/resumed.session"); err == nil {
		t.Errorf("the new desk holds a restored session file: %s", out)
	}
	r.cancel(t)
}

// An agent that declares no session saves none: no record, no blob, no row and no line of the portal's log, and a
// message to its ended task starts the next run on the summary the page's text gives, as it did before sessions were
// saved, with no row about a session.
func TestAnAgentThatDeclaresNoSessionSavesNothingAndItsReopenedTaskStartsOnTheSummary(t *testing.T) {
	r := startSessionRun(t)
	out, err := runCmd("docker", "exec", "-u", "0", r.desk, "rm", "/usr/local/lib/harness/standin.session")
	if err != nil {
		t.Fatalf("take away the standin's session declaration: %v: %s", err, out)
	}
	r.play(t, "wait also add a test\npublish /desk/page.html Done.\n", "<h1>Test added</h1>")
	r.say("also add a test")
	standinWait(t, r.desk, 2*time.Minute, "the task done", taskIs(t, r.db, r.id, domain.Done))
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
	if got, found, err := r.db.SavedSession(context.Background(), r.id); err != nil || found {
		t.Errorf("the task has a saved session %+v (found %v, %v), want none", got, found, err)
	}
	if keys := r.sessionKeys(t); len(keys) != 0 {
		t.Errorf("the blob store holds %v under sessions/, want nothing", keys)
	}
	if notes := r.sessionNotes(t); len(notes) != 0 {
		t.Errorf("the task's rows say %q, want no row about the session", notes)
	}
	log, err := os.ReadFile(r.pt.p.log)
	must(t, err)
	if strings.Contains(string(log), "session") {
		t.Errorf("the portal log mentions the session:\n%s", log)
	}
	t.Logf("no record, no blob under sessions/, no session row, no session line in the portal log (%d bytes)", len(log))

	r.say("now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	var heard string
	eventually(t, 2*time.Minute, "the second run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, "now update the docs")
	})
	rows := rowsText(t, r.lazyTask)
	t.Logf("the second run's agent heard:\n%s", heard)
	t.Logf("the event rows:\n%s", rows)
	if got, want := strings.TrimSpace(heard), reopenLine+"\n\nnow update the docs"; got != want {
		t.Errorf("the second run's agent heard %q, want the summary's reopen line, a blank line, then the message", got)
	}
	if strings.Contains(rows, domain.PhaseSessionResume) || strings.Contains(rows, domain.PhaseSessionNotResumed) {
		t.Errorf("the rows say something of a session though none was saved:\n%s", rows)
	}
	r.cancel(t)
}

// resumeLine is the line the runner types to a reopened task's agent whose saved session it put back.
const resumeLine = "[desk] This task was reopened after it ended, and your session was put back as it was. Files that were never pushed are gone; the conversation so far is also in " + handoverFile + ". The message that reopened the task follows."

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
