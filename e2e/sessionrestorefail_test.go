package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// reopenedAfterSave ends a task whose agent's session was saved, waits for its containers to go, takes edit of the
// saved state, then sends the message that reopens it and waits for the agent of the second run to hear it.
func reopenedAfterSave(t *testing.T, r sessionRun, edit func(t *testing.T, r sessionRun, saved domain.SavedSession)) (heard, rows string) {
	t.Helper()
	r.play(t, "wait also add a test\npublish /desk/page.html Done.\n", "<h1>Test added</h1>")
	r.say("also add a test")
	standinWait(t, r.desk, 2*time.Minute, "the first run done", taskIs(t, r.db, r.id, domain.Done))
	endKeepWindow(t, r.svc, r.id)
	eventually(t, 2*time.Minute, "the first run's containers released", func() bool { return len(remaining(t, r.prefix)) == 0 })
	saved, found, err := r.db.SavedSession(context.Background(), r.id)
	if edit != nil && (err != nil || !found) {
		t.Fatalf("no saved session: %v", err)
	}
	if edit != nil {
		edit(t, r, saved)
	}
	r.say("now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, r.db, r.id, domain.Running))
	eventually(t, 2*time.Minute, "the second run's agent hears the message", func() bool {
		heard, _ = runCmd("docker", "exec", r.desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, "now update the docs")
	})
	return heard, rowsText(t, r.lazyTask)
}

// A saved file the bucket no longer holds is a download that fails. The reopened task still starts, on the summary the
// page's text gives, nothing of the session is put in the new desk, and one row says why.
func TestAReopenedTaskWhoseSavedFileIsGoneStartsOnTheSummaryAndARowSaysWhy(t *testing.T) {
	r := startSessionRun(t)
	heard, rows := reopenedAfterSave(t, r, func(t *testing.T, r sessionRun, saved domain.SavedSession) {
		_, err := r.backend.DeleteObject("moor", domain.SessionBlobKey(r.id, saved.Files[0].Sum))
		must(t, err)
	})
	why := domain.NoteText(domain.PhaseSessionNotResumed, domain.UnresumedWords("standin", "its saved files could not be fetched"))
	t.Logf("the second run's agent heard:\n%s", heard)
	t.Logf("the event rows:\n%s", rows)
	if got, want := strings.TrimSpace(heard), reopenLine+"\n\nnow update the docs"; got != want {
		t.Errorf("the second run's agent heard %q, want the summary's reopen line, a blank line, then the message", got)
	}
	if !strings.Contains(rows, why) {
		t.Errorf("the rows do not say %q", why)
	}
	if out, err := runCmd("docker", "exec", r.desk, "test", "-e", "/desk/resumed.session"); err == nil {
		t.Errorf("the new desk holds a restored session file: %s", out)
	}
	r.cancel(t)
}

// An agent that declares no session saves none, so a message to its ended task starts the next run on the summary the
// page's text gives, as it did before sessions were saved, with no row about a session.
func TestAReopenedTaskWithNoSavedSessionStartsOnTheSummaryAndTheRowsSayNothingOfIt(t *testing.T) {
	r := startSessionRun(t)
	if out, err := runCmd("docker", "exec", "-u", "0", r.desk, "rm", "/usr/local/lib/harness/standin.session"); err != nil {
		t.Fatalf("take away the standin's session declaration: %v: %s", err, out)
	}
	heard, rows := reopenedAfterSave(t, r, nil)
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
