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

func TestAReopenedTasksSecondSaveReplacesTheFirstSessionInTheBlobStore(t *testing.T) {
	r := startSessionRun(t)
	r.play(t, "wait also add a test\npublish /desk/page.html Done.\n", "<h1>Test added</h1>")
	r.say("also add a test")
	standinWait(t, r.desk, 2*time.Minute, "the first run done", taskIs(t, r.db, r.id, domain.Done))
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, "the first run's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
	first, found, err := r.db.SavedSession(context.Background(), r.id)
	if err != nil || !found || first.Run != 1 || len(first.Files) != 1 {
		t.Fatalf("the first save is %+v (found %v, %v), want one file of run 1", first, found, err)
	}
	firstKey := domain.SessionBlobKey(r.id, first.Files[0].Sum)
	firstBytes, err := r.blob(t, firstKey)
	must(t, err)

	r.say("now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	eventually(t, 2*time.Minute, "the second run's agent hears the reopen line", func() bool {
		out, _ := runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(out, "This task was reopened")
	})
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
	t.Logf("blobs under sessions/ after the second save: %v", r.sessionKeys(t))
}

func TestAnAgentThatDeclaresNoSessionSavesNothingAndTheRowsAndLogSayNothing(t *testing.T) {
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
}
