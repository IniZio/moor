package answer_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// heldBlobs is a blob store over a map of keys to bytes.
type heldBlobs map[string][]byte

func (b heldBlobs) Get(_ context.Context, key string, _ domain.BlobRange) (io.ReadCloser, error) {
	data, ok := b[key]
	if !ok {
		return nil, domain.ErrBlobAbsent
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (b heldBlobs) Head(_ context.Context, key string) (domain.BlobInfo, error) {
	data, ok := b[key]
	if !ok {
		return domain.BlobInfo{}, domain.ErrBlobAbsent
	}
	sum := domain.BlobSum(sha256.Sum256(data))
	return domain.BlobInfo{Size: int64(len(data)), Sum: &sum}, nil
}

func (b heldBlobs) Delete(_ context.Context, key string) error { delete(b, key); return nil }

func (heldBlobs) List(context.Context, string, string, int) (domain.BlobPage, error) {
	return domain.BlobPage{}, fmt.Errorf("not listed here")
}

func (heldBlobs) PresignPut(context.Context, string, int64, domain.BlobSum, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, fmt.Errorf("not uploaded here")
}

func (heldBlobs) PresignGet(context.Context, string, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, domain.ErrNoBlobStore
}

// pictureForge is a forge that stores pictures: it keeps what each saved task stored last, and says whether a store
// ran while the delivery's lock was held.
type pictureForge struct {
	*poster
	rows     *deliveries
	stored   map[domain.SpecName][]string
	refuse   error
	inLock   bool
	lastSeen domain.Delivery
}

func (f *pictureForge) Body(d domain.Delivery) string {
	f.lastSeen = d
	return f.poster.Body(d)
}

func (f *pictureForge) Writer(context.Context) (answer.Writer, error) { return f, nil }

func (f *pictureForge) StorePictures(_ context.Context, _ domain.DeliveryTarget, spec domain.SpecName, files []domain.PictureFile) (map[string]string, error) {
	if f.rows.mu.TryLock() {
		f.rows.mu.Unlock()
	} else {
		f.inLock = true
	}
	if f.refuse != nil {
		return nil, f.refuse
	}
	shown := map[string]string{}
	f.stored[spec] = nil
	for _, file := range files {
		f.stored[spec] = append(f.stored[spec], file.Path+"="+string(file.Body))
		shown[file.Path] = "https://forge.example/acme/app/blob/" + string(spec) + "/" + file.Path + "?raw=true"
	}
	return shown, nil
}

type pictureRig struct {
	*rig
	forge *pictureForge
	blobs heldBlobs
}

func newPictureRig(t *testing.T) *pictureRig {
	t.Helper()
	r := newRig(t)
	blobs := heldBlobs{}
	r.tasks = task.New(r.mem, tasktest.NewClock(time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)), task.Config{Answerable: map[domain.EventSource]bool{"forge": true}, Blobs: blobs})
	f := &pictureForge{poster: r.poster, rows: r.rows, stored: map[domain.SpecName][]string{}}
	r.svc = answer.New(answer.Deps{Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": f}, Clock: tasktest.NewClock(time.Now()), Blobs: blobs})
	return &pictureRig{rig: r, forge: f, blobs: blobs}
}

// publishFiles publishes files of task id as a version with the summary, the page first.
func (r *pictureRig) publishFiles(id domain.TaskID, summary string, files map[string]string) {
	r.t.Helper()
	m := &domain.ResultManifest{Entry: "page.html"}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		sum := domain.BlobSum(sha256.Sum256([]byte(files[p])))
		r.blobs[domain.ResultBlobKey(id, sum)] = []byte(files[p])
		kind := "image/png"
		if strings.HasSuffix(p, ".html") {
			kind = "text/html"
		}
		m.Files = append(m.Files, domain.ResultFile{Path: p, Size: int64(len(files[p])), Sum: sum, ContentType: kind})
	}
	in := task.PublishInput{Line: "8 passed", Summary: summary, EntryURL: "https://portal.example.test/results/" + string(id) + "/{version}", Digest: "d-" + summary, Manifest: m}
	if _, err := r.svc.Publish(context.Background(), id, in); err != nil {
		r.t.Fatal(err)
	}
}

func TestTheCommentShowsOnlyThePicturesTheSummaryNamesStoredBeforeTheLock(t *testing.T) {
	r := newPictureRig(t)
	id := r.running("evidence")
	r.publishFiles(id, "![home](shots/home.png) and ![login](shots/login.png)", map[string]string{
		"page.html": "<p>page</p>", "shots/home.png": "home", "shots/login.png": "login", "shots/unused.png": "unused",
	})
	if got := r.forge.stored["evidence"]; strings.Join(got, " ") != "shots/home.png=home shots/login.png=login" {
		t.Errorf("stored %v, want only the two pictures the summary names", got)
	}
	if r.forge.inLock {
		t.Error("the pictures were stored while the delivery was locked")
	}
	shown := r.forge.lastSeen.Sections["evidence"].Pictures
	if shown["shots/home.png"] != "https://forge.example/acme/app/blob/evidence/shots/home.png?raw=true" || len(shown) != 2 {
		t.Errorf("section pictures %v", shown)
	}
}

func TestTwoSavedTasksOnOnePullRequestKeepEachOthersPictures(t *testing.T) {
	r := newPictureRig(t)
	a, b := r.running("evidence"), r.running("review")
	r.publishFiles(a, "![a](a.png)", map[string]string{"page.html": "p", "a.png": "A"})
	r.publishFiles(b, "![b](b.png)", map[string]string{"page.html": "p", "b.png": "B"})
	got := r.forge.lastSeen.Sections
	if got["evidence"].Pictures["a.png"] == "" || got["review"].Pictures["b.png"] == "" {
		t.Errorf("sections %+v: each should keep its own pictures", got)
	}
	if len(r.forge.stored["evidence"]) != 1 || len(r.forge.stored["review"]) != 1 {
		t.Errorf("stored %v", r.forge.stored)
	}
}

func TestARefusedStoreStillWritesTheCommentAndNotesWhyOnTheTask(t *testing.T) {
	r := newPictureRig(t)
	r.forge.refuse = fmt.Errorf("%w on acme/app to show pictures in the comment", domain.ErrNoContentsWrite)
	id := r.running("evidence")
	r.publishFiles(id, "![home](shots/home.png)", map[string]string{"page.html": "p", "shots/home.png": "home"})
	if r.poster.creates != 1 || r.forge.lastSeen.Sections["evidence"].Pictures != nil {
		t.Errorf("%d comments, section %+v: want the comment, with no pictures", r.poster.creates, r.forge.lastSeen.Sections["evidence"])
	}
	if r.state(id) != domain.Done {
		t.Errorf("task is %s", r.state(id))
	}
	row, found, err := r.mem.NewestNote(context.Background(), id, domain.PhasePicturesFailed)
	text := noteText(row)
	want := "pictures not shown: the GitHub App needs contents: write on acme/app to show pictures in the comment"
	if err != nil || !found || text != want {
		t.Errorf("note %q, %v, %v; want %q", text, found, err, want)
	}
}

func TestATryStoresNoPictures(t *testing.T) {
	r := newPictureRig(t)
	ctx := context.Background()
	_, err := r.tasks.StartByEvent(ctx, task.EventInput{
		ID: "m1", Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Spec: domain.Spec{Name: "evidence", File: "tasks/evidence.yaml"},
		Event: domain.Event{Source: "forge", Group: "acme/app#7", Rev: "abc"}, Prompt: "p", ArmRun: "m1",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := r.tasks.Report(ctx, "m1", rep); err != nil {
			t.Fatal(err)
		}
	}
	r.publishFiles("m1", "![home](shots/home.png)", map[string]string{"page.html": "p", "shots/home.png": "home"})
	if len(r.forge.stored) != 0 || r.poster.creates != 0 {
		t.Errorf("a Try stored %v and made %d comments", r.forge.stored, r.poster.creates)
	}
}

// flakyComment is a picture forge whose first comment post fails as a source that is down, and counts its stores.
type flakyComment struct {
	*pictureForge
	failed bool
	stores int
}

func (f *flakyComment) Writer(context.Context) (answer.Writer, error) { return f, nil }

func (f *flakyComment) Post(ctx context.Context, t domain.DeliveryTarget, body string) (string, error) {
	if !f.failed {
		f.failed = true
		return "", &domain.SourceError{Reason: "GitHub answered 502", Down: true, Err: errors.New("POST comments: 502")}
	}
	return f.pictureForge.Post(ctx, t, body)
}

func (f *flakyComment) StorePictures(ctx context.Context, t domain.DeliveryTarget, spec domain.SpecName, files []domain.PictureFile) (map[string]string, error) {
	f.stores++
	return f.pictureForge.StorePictures(ctx, t, spec, files)
}

func TestACommentTriedAgainAfterGitHubFailedItStoresThePicturesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newPictureRig(t)
		f := &flakyComment{pictureForge: r.forge}
		r.svc = answer.New(answer.Deps{Tasks: r.tasks, Reads: r.mem, Deliveries: r.rows, Posters: map[domain.EventSource]answer.Poster{"forge": f}, Clock: tasktest.NewClock(time.Now()), Blobs: r.blobs})
		id := r.running("evidence")
		r.publishFiles(id, "![home](shots/home.png)", map[string]string{"page.html": "p", "shots/home.png": "home"})
		if f.stores != 1 || r.poster.creates != 1 || r.forge.lastSeen.Sections["evidence"].Pictures["shots/home.png"] == "" {
			t.Errorf("%d stores, %d comments, section %+v: want the pictures stored once and shown in one comment", f.stores, r.poster.creates, r.forge.lastSeen.Sections["evidence"])
		}
	})
}
