package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/IniZio/moor/internal/domain"
)

func TestAnEndedTasksSessionIsSavedBeforeItsContainersAreReleased(t *testing.T) {
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	l := newLazyTask(t, lazyOpts{env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret", "PORTAL_KEEP_WINDOW=12s",
	}})
	desk := l.name("desk")
	deskWrite(t, desk, "/desk/page1.html", "<h1>Test added</h1>")
	deskWrite(t, desk, "/desk/script", "wait also add a test\npublish /desk/page1.html Added the test.\n")
	deskWrite(t, desk, "/desk/go", "")
	promptHeard(t, desk)
	b, _ := json.Marshal(map[string]string{"text": "also add a test"})
	post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
	standinWait(t, desk, 2*time.Minute, "the task done on its publish", taskIs(t, l.db, l.id, domain.Done))
	id := strings.TrimSpace(deskRead(t, desk, "/share/standin/session"))
	wrote, err := runCmd("docker", "exec", "-u", "2000000000", desk, "sh", "-c", "cat \"$HOME/.standin/sessions/$1.log\"", "sh", id)
	if err != nil || !strings.Contains(wrote, "heard also add a test") {
		t.Fatalf("the standin's session file holds %q, %v", wrote, err)
	}
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })

	saved, found, err := l.db.SavedSession(context.Background(), l.id)
	path := "sessions/" + id + ".log"
	if err != nil || !found || saved.Harness != "standin" || len(saved.Files) != 1 || saved.Files[0].Path != path || saved.Files[0].Size != int64(len(wrote)) {
		t.Fatalf("the task's saved session is %+v (found %v, %v), want %s of %d bytes", saved, found, err, path, len(wrote))
	}
	obj, err := backend.GetObject("moor", domain.SessionBlobKey(l.id, saved.Files[0].Sum), nil)
	must(t, err)
	held, err := io.ReadAll(obj.Contents)
	_ = obj.Contents.Close()
	must(t, err)
	if string(held) != wrote {
		t.Fatalf("the blob store holds %q, want the bytes the standin wrote, %q", held, wrote)
	}
	t.Logf("saved %s, %d bytes, of run %d at %v:\n%s", path, len(held), saved.Run, saved.SavedAt, held)
}
