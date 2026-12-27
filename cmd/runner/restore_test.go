package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

const (
	restoredID   = "5f0e2b19-made-up"
	restoredPath = "projects/-workspace/" + restoredID + ".jsonl"
	restoredBody = "{\"type\":\"user\",\"text\":\"the secret word is heron\"}\n"
)

// savedSession stores files in a bucket by their content, as a save does, and gives the restore a start carries for them.
func savedSession(t *testing.T, files map[string]string) *wire.SessionRestore {
	t.Helper()
	store, err := blobs.New(blobstest.StartStrict(t))
	if err != nil {
		t.Fatal(err)
	}
	out := &wire.SessionRestore{}
	for p, body := range files {
		get := storeSessionFile(t, store, body)
		out.Files = append(out.Files, wire.SessionGet{Path: p, Size: int64(len(body)), SHA256: sumOf(body), URL: get.URL, Header: get.Header})
	}
	return out
}

// storeSessionFile puts body under its session key, as the runner's upload does, and gives the address that reads it.
func storeSessionFile(t *testing.T, store *blobs.Store, body string) domain.BlobUpload {
	t.Helper()
	ctx := context.Background()
	var sum domain.BlobSum
	if err := sum.UnmarshalText([]byte(sumOf(body))); err != nil {
		t.Fatal(err)
	}
	key := domain.SessionBlobKey("t1", sum)
	up, err := store.PresignPut(ctx, key, int64(len(body)), sum, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, up.URL, bytes.NewReader([]byte(body)))
	for k, v := range up.Header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("store the session file: %v %v", res, err)
	}
	_ = res.Body.Close()
	get, err := store.PresignGet(ctx, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return get
}

// reopenedStart is a typed start of a task reopened after its containers went, with the line that reopened it held.
func reopenedStart(harness string, session *wire.SessionRestore) wire.TaskStart {
	s := typedStart("t1", 2, "fix the build")
	s.Harness = harness
	s.Handover = "# The conversation so far\n"
	s.Held = []wire.HeldLine{{ID: "l1", Text: "and add a test"}}
	s.Session = session
	return s
}

// startReopened starts s on a desk whose image declares the fake agent's session, and gives the lines its agent was
// typed and the notes the launch sent.
func startReopened(t *testing.T, s wire.TaskStart) (*rig, []string, []string) {
	t.Helper()
	return startReopenedOn(t, newRig(t), s)
}

// startReopenedOn is startReopened on a rig the caller has set up.
func startReopenedOn(t *testing.T, g *rig, s wire.TaskStart) (*rig, []string, []string) {
	t.Helper()
	g.promptWait = time.Hour
	g.host.Put("/usr/local/lib/harness/fake", "#!/bin/bash.real\nexec fake\n")
	g.host.Put("/usr/local/lib/harness/fake.session", fakeSession)
	g.host.Put("/usr/local/lib/harness/plain", "#!/bin/bash.real\nexec plain\n")
	ls, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, ls)
	if err := call(g.ctx, ls, wire.KindTaskStart, s, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if err := listTools(g, ls, "L1"); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the prompt noted", noteIs("t1", domain.PhasePrompt))
	var notes []string
	for _, n := range g.notesOn(t, ls) {
		if phase, detail := domain.NotePhase(n.Text); phase == domain.PhaseSessionNotResumed {
			notes = append(notes, detail)
		}
	}
	return g, g.desks.core("t1").Sent(sessionName), notes
}

// A reopened start puts the saved bytes back below the declared folder and the id in the declared id file, where the
// launcher finds it and resumes, and types the resume line, not the line that sends the agent to the summary.
func TestARestoredStartPutsTheSavedBytesBackAndTheIDWhereTheLauncherResumesIt(t *testing.T) {
	g, sent, notes := startReopened(t, reopenedStart("fake", savedSession(t, map[string]string{restoredPath: restoredBody})))
	if got, _ := g.host.File("~/.fake/" + restoredPath); got != restoredBody {
		t.Errorf("the desk holds %q at %s, want the saved bytes %q", got, restoredPath, restoredBody)
	}
	if got, _ := g.host.File("/share/fake/session"); strings.TrimSpace(got) != restoredID {
		t.Errorf("the id file holds %q, want %q", got, restoredID)
	}
	if !slices.Equal(sent, []string{runner.ResumeLine + "\n\nand add a test"}) {
		t.Errorf("the agent was typed %q, want the resume line, a blank line, then the held line", sent)
	}
	if len(notes) != 0 {
		t.Errorf("notes %q on a session put back", notes)
	}
}

// Each restore that fails starts the agent on the summary exactly as a start without a session does, writes nothing in
// the declared folder, and sends one note that says why in words.
func TestARestoreThatFailsStartsOnTheSummaryWithOneNoteSayingWhy(t *testing.T) {
	cases := []struct {
		name, harness, why string
		session            func(t *testing.T) *wire.SessionRestore
	}{
		{"a file whose bytes differ", "fake", "a saved file is not the one that was saved", func(t *testing.T) *wire.SessionRestore {
			s := savedSession(t, map[string]string{restoredPath: restoredBody})
			s.Files[0].SHA256 = sumOf("other bytes")
			return s
		}},
		{"a file of another size", "fake", "a saved file is not the one that was saved", func(t *testing.T) *wire.SessionRestore {
			s := savedSession(t, map[string]string{restoredPath: restoredBody})
			s.Files[0].Size++
			return s
		}},
		{"a file the store no longer holds", "fake", "its saved files could not be fetched", func(t *testing.T) *wire.SessionRestore {
			s := savedSession(t, map[string]string{restoredPath: restoredBody})
			s.Files[0].URL = strings.Replace(s.Files[0].URL, sumOf(restoredBody), sumOf("gone"), 1)
			return s
		}},
		{"a path that leaves the folder", "fake", "its saved files are not the session this desk image declares", func(t *testing.T) *wire.SessionRestore {
			s := savedSession(t, map[string]string{restoredPath: restoredBody})
			s.Files[0].Path = "projects/../../.bashrc"
			return s
		}},
		{"a file the declaration does not name", "fake", "its saved files are not the session this desk image declares", func(t *testing.T) *wire.SessionRestore {
			return savedSession(t, map[string]string{"settings.json": "{}"})
		}},
		{"an image that declares no session", "plain", "this desk image keeps no session for plain", func(t *testing.T) *wire.SessionRestore {
			return savedSession(t, map[string]string{restoredPath: restoredBody})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { fellBack(t, c.harness, c.why, c.session(t)) })
	}
}

// fellBack starts a reopened task with session and checks it started on the summary, wrote nothing and noted why once.
func fellBack(t *testing.T, harness, why string, session *wire.SessionRestore) {
	t.Helper()
	g, sent, notes := startReopened(t, reopenedStart(harness, session))
	if !slices.Equal(sent, []string{runner.ReopenLine + "\n\nand add a test"}) {
		t.Errorf("the agent was typed %q, want the summary's reopen line, a blank line, then the held line", sent)
	}
	if want := []string{domain.UnresumedWords(harness, why)}; !slices.Equal(notes, want) {
		t.Errorf("notes %q, want %q", notes, want)
	}
	if got, ok := g.host.File("~/.fake/" + restoredPath); ok {
		t.Errorf("the desk holds %q at %s after a failed restore", got, restoredPath)
	}
	if got, ok := g.host.File("/share/fake/session"); ok {
		t.Errorf("the id file holds %q after a failed restore", got)
	}
}

// A download that stalls after its headers, as a bucket under load does, is given up at the limit, not waited for: the
// agent starts on the summary with one note that says the files could not be fetched, and nothing is written.
func TestADownloadThatStallsIsGivenUpAtTheLimitAndTheAgentStartsOnTheSummary(t *testing.T) {
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(stall.Close)
	s := savedSession(t, map[string]string{restoredPath: restoredBody})
	s.Files[0].URL, s.Files[0].Header = stall.URL, nil
	g := newRig(t)
	g.restoreWait = 300 * time.Millisecond
	began := time.Now()
	g, sent, notes := startReopenedOn(t, g, reopenedStart("fake", s))
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the start took %v, want it to give up near the %v limit", took, g.restoreWait)
	}
	if !slices.Equal(sent, []string{runner.ReopenLine + "\n\nand add a test"}) {
		t.Errorf("the agent was typed %q, want the summary's reopen line, a blank line, then the held line", sent)
	}
	if want := []string{domain.UnresumedWords("fake", "its saved files could not be fetched")}; !slices.Equal(notes, want) {
		t.Errorf("notes %q, want %q", notes, want)
	}
	if got, ok := g.host.File("~/.fake/" + restoredPath); ok {
		t.Errorf("the desk holds %q at %s after a stalled download", got, restoredPath)
	}
}

// An id file that already holds another id means the agent started a session of its own before the saved one came back.
// The saved files are not written beside it, and the agent starts on the summary with one note that says why.
func TestASessionTheAgentStartedBeforeTheSavedOneCameBackIsLeftAloneAndNoted(t *testing.T) {
	g := newRig(t)
	g.host.Put("/share/fake/session", "a-newer-session\n")
	g, sent, notes := startReopenedOn(t, g, reopenedStart("fake", savedSession(t, map[string]string{restoredPath: restoredBody})))
	if !slices.Equal(sent, []string{runner.ReopenLine + "\n\nand add a test"}) {
		t.Errorf("the agent was typed %q, want the summary's reopen line, a blank line, then the held line", sent)
	}
	if want := []string{domain.UnresumedWords("fake", "it started a new session before the saved one was put back")}; !slices.Equal(notes, want) {
		t.Errorf("notes %q, want %q", notes, want)
	}
	if got, ok := g.host.File("~/.fake/" + restoredPath); ok {
		t.Errorf("the desk holds %q at %s beside another session", got, restoredPath)
	}
	if got, _ := g.host.File("/share/fake/session"); strings.TrimSpace(got) != "a-newer-session" {
		t.Errorf("the id file holds %q, want the newer session's id left as it was", got)
	}
}
