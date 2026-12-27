package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/adapter/blobs/blobstest"
	"github.com/IniZio/moor/internal/domain"
)

// agedFilesRig is a portal whose blob store stamps every blob two days old, and whose sweep runs every 20 ms.
func agedFilesRig(t *testing.T) filesRig {
	t.Helper()
	store, err := blobs.New(blobstest.StartStamped(t, func() time.Time { return time.Now().Add(-48 * time.Hour) }))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t, func(c *config) { c.blobStore, c.sessionSweepEvery = store, 20*time.Millisecond })
	a.withRepos()
	return filesRig{app: a, blobs: store}
}

func (r filesRig) keys() []string {
	r.t.Helper()
	page, err := r.blobs.List(context.Background(), "", "", domain.MaxBlobPage)
	if err != nil {
		r.t.Fatal(err)
	}
	keys := make([]string, len(page.Entries))
	for i, e := range page.Entries {
		keys[i] = e.Key
	}
	return keys
}

// keepSession writes the row of a saved session of id naming bodies, saved at, then uploads the files. The rig stamps
// every blob two days old, so a file with no row yet is a stray the running sweep takes. A real save never shows that
// window, because its files are young.
func (r filesRig) keepSession(id string, at time.Time, bodies ...string) {
	r.t.Helper()
	ss := domain.SavedSession{Task: domain.TaskID(id), Harness: "claude", Run: 1, SavedAt: at}
	for i, b := range bodies {
		ss.Files = append(ss.Files, domain.SessionFile{Path: string(rune('a' + i)), Size: int64(len(b)), Sum: sha256.Sum256([]byte(b))})
	}
	if wrote, err := r.store().SaveSession(context.Background(), ss); err != nil || !wrote {
		r.t.Fatalf("save the row of task %s: %v %v", id, wrote, err)
	}
	for _, b := range bodies {
		r.saveSession(id, b)
	}
}

func hasKey(keys []string, id, body string) bool {
	want := domain.SessionBlobKey(domain.TaskID(id), sha256.Sum256([]byte(body)))
	for _, k := range keys {
		if k == want {
			return true
		}
	}
	return false
}

func TestAPortalSweepsAnExpiredSessionAndTheKeysNoRowNamesAndLeavesResults(t *testing.T) {
	t.Parallel()
	r := agedFilesRig(t)
	expired, kept, stray := string(r.startTask("expired")), string(r.startTask("kept")), "9999"
	r.keepSession(expired, time.Now().Add(-40*24*time.Hour), "expired session")
	r.keepSession(kept, time.Now().Add(-24*time.Hour), "kept session")
	r.saveSession(kept, "an earlier save of the kept task")
	r.saveSession(stray, "a task with no row")
	page := domain.ResultBlobKey(domain.TaskID(kept), sha256.Sum256([]byte("page")))
	up, err := r.blobs.PresignPut(context.Background(), page, 4, sha256.Sum256([]byte("page")), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	put, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, up.URL, strings.NewReader("page"))
	for k, v := range up.Header {
		put.Header.Set(k, v)
	}
	if res, err := http.DefaultClient.Do(put); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("put the result: %v %v", res, err)
	}
	eventually(t, "the sweep to leave the kept session, its row and the result alone", func() bool {
		keys := r.keys()
		return len(keys) == 2 && hasKey(keys, kept, "kept session") && keys[0] == page && rows(t, r.app, "SELECT count(*) FROM task_sessions") == 1
	})
}

func TestTheSavedDaysInTheSettingsDecideWhenAPortalDropsASession(t *testing.T) {
	t.Parallel()
	r := agedFilesRig(t)
	short, recent := string(r.startTask("short")), string(r.startTask("recent"))
	r.keepSession(short, time.Now().Add(-3*24*time.Hour), "three days old")
	r.keepSession(recent, time.Now().Add(-24*time.Hour), "one day old")
	time.Sleep(200 * time.Millisecond)
	if n := rows(t, r.app, "SELECT count(*) FROM task_sessions"); n != 2 {
		t.Fatalf("%d rows, want both: the default keeps a session 30 days", n)
	}
	if _, err := r.store().SaveSettings(context.Background(), domain.SettingsWrite{Base: len(r.settingsVersions()), Text: "session_days: 2\n", By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the three-day-old session's row and file to go and the one-day-old session's to stay", func() bool {
		keys := r.keys()
		return rows(t, r.app, "SELECT count(*) FROM task_sessions") == 1 && len(keys) == 1 && hasKey(keys, recent, "one day old")
	})
}

func TestAPortalWithNoBlobStoreRunsNoSweep(t *testing.T) {
	t.Parallel()
	if s := sessionSweepOf(config{blobStore: domain.NoBlobs{}}, nil, nil, nil); s != nil {
		t.Errorf("a portal with no blob store has a sweep: %+v", s)
	}
	if s := sessionSweepOf(config{}, nil, nil, nil); s != nil {
		t.Errorf("a portal with a nil blob store has a sweep: %+v", s)
	}
}
