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
	id, wrote, first := r.firstRunSaved(t)
	heard := r.reopen(t, "now update the docs")
	checkResumed(t, resumeSeen{
		resumed: deskRead(t, r.desk, "/desk/resumed.log"), restored: deskRead(t, r.desk, "/desk/resumed.session"), heard: heard, rows: rowsText(t, r.lazyTask),
	}, id, wrote, first.rec)
	second := r.secondRunSaved(t)
	r.checkSecondSave(t, first, second)
	r.thirdRunStartsOnTheSummary(t, second)
	r.cancel(t)
}

// savedFile is a session file as the record and the blob store hold it.
type savedFile struct {
	rec        domain.SavedSession
	key, bytes string
}

// release ends the keep window and waits for the task's containers to go.
func (r sessionRun) release(t *testing.T, what string) {
	t.Helper()
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, what+" released", func() bool { return len(remaining(t, r.prefix)) == 0 })
}

// reopen sends a message to the ended task and waits for the new run's agent to hear it, giving all it has heard.
func (r sessionRun) reopen(t *testing.T, message string) string {
	t.Helper()
	r.say(message)
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	var heard string
	eventually(t, 2*time.Minute, "the reopened run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, message)
	})
	return heard
}

// saved reads the task's saved session and the one file of it from the blob store.
func (r sessionRun) saved(t *testing.T) savedFile {
	t.Helper()
	rec, found, err := r.db.SavedSession(context.Background(), r.id)
	must(t, err)
	if !found || len(rec.Files) != 1 {
		t.Fatalf("the saved session is %+v (found %v), want one file", rec, found)
	}
	key := domain.SessionBlobKey(r.id, rec.Files[0].Sum)
	bytes, err := r.blob(t, key)
	must(t, err)
	return savedFile{rec: rec, key: key, bytes: bytes}
}

// firstRunSaved plays the first run to its end and checks its session was saved when the containers went, giving the
// session's id, the file the stand-in wrote and what was saved.
func (r sessionRun) firstRunSaved(t *testing.T) (id, wrote string, first savedFile) {
	t.Helper()
	r.play(t, "wait also add a test\npublish /desk/page.html Done.\n", "<h1>Test added</h1>")
	promptHeard(t, r.desk)
	r.say("also add a test")
	standinWait(t, r.desk, 2*time.Minute, "the first run done", taskIs(t, r.db, r.id, domain.Done))
	id = strings.TrimSpace(deskRead(t, r.desk, "/share/standin/session"))
	wrote, err := runCmd("docker", "exec", "-u", "2000000000", r.desk, "sh", "-c", "cat \"$HOME/.standin/sessions/$1.log\"", "sh", id)
	if err != nil || !strings.Contains(wrote, "heard also add a test") {
		t.Fatalf("the standin's session file holds %q, %v", wrote, err)
	}
	r.release(t, "the first run's containers")
	first = r.saved(t)
	path := "sessions/" + id + ".log"
	if rec := first.rec; rec.Harness != "standin" || rec.Run != 1 || rec.Files[0].Path != path || rec.Files[0].Size != int64(len(wrote)) {
		t.Fatalf("the first save is %+v, want %s of %d bytes of run 1", rec, path, len(wrote))
	}
	if first.bytes != wrote {
		t.Fatalf("the blob store holds %q, want the bytes the standin wrote, %q", first.bytes, wrote)
	}
	return id, wrote, first
}

// secondRunSaved ends the reopened run on its publish and gives the session it saved.
func (r sessionRun) secondRunSaved(t *testing.T) savedFile {
	t.Helper()
	r.play(t, "publish /desk/page.html Done.\n", "<h1>Docs updated</h1>")
	eventually(t, 3*time.Minute, "the second run's session saved", func() bool {
		got, found, err := r.db.SavedSession(context.Background(), r.id)
		return err == nil && found && got.Run == 2
	})
	r.release(t, "the second run's containers")
	return r.saved(t)
}

func (r sessionRun) checkSecondSave(t *testing.T, first, second savedFile) {
	t.Helper()
	if !strings.HasPrefix(second.bytes, first.bytes) || !strings.Contains(second.bytes, "heard "+resumeLine) {
		t.Errorf("the second blob holds %q, want the first run's session put back, then what the second run's agent heard", second.bytes)
	}
	if keys := r.sessionKeys(t); !slices.Equal(keys, slices.Sorted(slices.Values([]string{first.key, second.key}))) {
		t.Errorf("the blob store holds %v under sessions/, want the first save's key left for the sweep and the second's", keys)
	}
	if held, err := r.blob(t, first.key); err != nil || held != first.bytes {
		t.Errorf("the first save's key holds %q, %v, want its own bytes untouched", held, err)
	}
	if !second.rec.SavedAt.After(first.rec.SavedAt) {
		t.Errorf("the record's time did not move: %v then %v", first.rec.SavedAt, second.rec.SavedAt)
	}
	t.Logf("first save: run %d, %s, %d bytes at %v\n%s", first.rec.Run, first.key, len(first.bytes), first.rec.SavedAt, first.bytes)
	t.Logf("second save: run %d, %s, %d bytes at %v\n%s", second.rec.Run, second.key, len(second.bytes), second.rec.SavedAt, second.bytes)
}

// thirdRunStartsOnTheSummary deletes the second save's file and reopens the task: it starts on the summary, puts
// nothing of the session in its desk, and one row says why.
func (r sessionRun) thirdRunStartsOnTheSummary(t *testing.T, second savedFile) {
	t.Helper()
	_, err := r.backend.DeleteObject("moor", second.key)
	must(t, err)
	heard := r.reopen(t, "and the license")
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
	r.release(t, "the ended task's containers")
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

	heard := r.reopen(t, "now update the docs")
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
