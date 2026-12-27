package task_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// heldBlobs is a blob store holding a map of keys to bytes. failDelete makes the next Delete fail.
type heldBlobs struct {
	blobs      map[string][]byte
	failDelete bool
}

func (b *heldBlobs) Get(context.Context, string, domain.BlobRange) (io.ReadCloser, error) {
	return nil, errors.New("not read here")
}

func (b *heldBlobs) Head(_ context.Context, key string) (domain.BlobInfo, error) {
	data, ok := b.blobs[key]
	if !ok {
		return domain.BlobInfo{}, domain.ErrBlobAbsent
	}
	sum := domain.BlobSum(sha256.Sum256(data))
	return domain.BlobInfo{Size: int64(len(data)), Sum: &sum}, nil
}

func (b *heldBlobs) Delete(_ context.Context, key string) error {
	if b.failDelete {
		b.failDelete = false
		return errors.New("the store is down")
	}
	delete(b.blobs, key)
	return nil
}

func (b *heldBlobs) List(context.Context, string, string, int) (domain.BlobPage, error) {
	return domain.BlobPage{}, errors.New("not listed here")
}

func (b *heldBlobs) PresignPut(context.Context, string, int64, domain.BlobSum, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, errors.New("not uploaded here")
}

func (b *heldBlobs) PresignGet(context.Context, string, time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{}, domain.ErrNoBlobStore
}

// put holds files under task id's keys and gives the manifest of them, entry first.
func (b *heldBlobs) put(id domain.TaskID, files map[string]string) *domain.ResultManifest {
	m := &domain.ResultManifest{Entry: "index.html"}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		sum := domain.BlobSum(sha256.Sum256([]byte(files[path])))
		b.blobs[domain.ResultBlobKey(id, sum)] = []byte(files[path])
		m.Files = append(m.Files, domain.ResultFile{Path: path, Size: int64(len(files[path])), Sum: sum, ContentType: "text/plain"})
	}
	return m
}

func withBlobs(t *testing.T, blobs domain.BlobStore) *harness {
	h := newHarness(t)
	c := cfg
	c.Blobs = blobs
	h.svc = task.New(h.mem, h.clock, c)
	return h
}

func manifestInput(digest string, m *domain.ResultManifest, w ...domain.Withdrawal) task.PublishInput {
	return task.PublishInput{Line: "ok", EntryURL: "https://pages.example/{version}", Digest: digest, Manifest: m, Withdraw: w}
}

func TestAManifestPublishNeedsEveryFileInTheStoreAsListed(t *testing.T) {
	blobs := &heldBlobs{blobs: map[string][]byte{}}
	h := withBlobs(t, blobs)
	id := h.reach(domain.Plain, domain.Running)
	m := blobs.put(id, map[string]string{"index.html": "<img src=a.png>", "a.png": "png"})
	missing := *m
	missing.Files = append(slices.Clone(m.Files), domain.ResultFile{Path: "b.png", Size: 1, ContentType: "image/png"})
	wrongSize := *m
	wrongSize.Files = slices.Clone(m.Files)
	wrongSize.Files[0].Size++
	noEntry := *m
	noEntry.Entry = "gone.html"
	for name, bad := range map[string]domain.ResultManifest{"a file not uploaded": missing, "a size the store does not hold": wrongSize, "an entry not listed": noEntry} {
		if _, err := h.svc.Publish(h.ctx(), id, manifestInput("d-"+name, &bad)); !errors.Is(err, task.ErrBadInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d1", m)))
	got, err := h.mem.Page(h.ctx(), id, 1)
	if err != nil || got.Manifest == nil || got.Manifest.Entry != "index.html" || len(got.Manifest.Files) != 2 {
		t.Fatalf("page = %+v, %v", got, err)
	}
}

func TestAPortalWithNoBlobStoreRefusesAManifestPlainly(t *testing.T) {
	h := newHarness(t)
	id := h.reach(domain.Plain, domain.Running)
	m := (&heldBlobs{blobs: map[string][]byte{}}).put(id, map[string]string{"index.html": "x"})
	if _, err := h.svc.Publish(h.ctx(), id, manifestInput("d1", m)); !errors.Is(err, domain.ErrNoBlobStore) {
		t.Fatalf("err = %v, want the store's own error", err)
	}
	h.ok(h.svc.Publish(h.ctx(), id, withdrawing("d2")))
}

func TestAWithdrawalDeletesTheBlobsOnlyWithdrawnVersionsName(t *testing.T) {
	blobs := &heldBlobs{blobs: map[string][]byte{}}
	h := withBlobs(t, blobs)
	id := h.reach(domain.Plain, domain.Running)
	v1 := blobs.put(id, map[string]string{"index.html": "one", "logo.png": "logo", "old.webm": "old"})
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d1", v1)))
	v2 := blobs.put(id, map[string]string{"index.html": "two", "logo.png": "logo"})
	blobs.failDelete = true
	again := manifestInput("d2", v2, domain.Withdrawal{Version: 1, Reason: "it showed a token"})
	if _, err := h.svc.Publish(h.ctx(), id, again); err == nil {
		t.Fatal("a delete the store refused was not reported")
	}
	var gone *domain.WithdrawnError
	if _, err := h.mem.Page(h.ctx(), id, 1); !errors.As(err, &gone) {
		t.Fatalf("version 1 serves while its blobs remain: %v", err)
	}
	h.ok(h.svc.Publish(h.ctx(), id, again))
	want := []string{domain.ResultBlobKey(id, sha256.Sum256([]byte("logo"))), domain.ResultBlobKey(id, sha256.Sum256([]byte("two")))}
	if got := slices.Sorted(maps.Keys(blobs.blobs)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Fatalf("the store holds %v, want only version 2's files %v", got, want)
	}
}

func TestAPublishDeletesTheBlobsOfTheVersionsItWithdrawsAndNoOthers(t *testing.T) {
	blobs := &heldBlobs{blobs: map[string][]byte{}}
	h := withBlobs(t, blobs)
	id := h.reach(domain.Plain, domain.Running)
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d1", blobs.put(id, map[string]string{"index.html": "one", "clip.webm": "clip"}))))
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d2", blobs.put(id, map[string]string{"index.html": "two"}), domain.Withdrawal{Version: 1, Reason: "wrong run"})))
	clip := domain.ResultBlobKey(id, sha256.Sum256([]byte("clip")))
	blobs.put(id, map[string]string{"index.html": "four", "clip.webm": "clip"})
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d3", blobs.put(id, map[string]string{"index.html": "three"}), domain.Withdrawal{Version: 2, Reason: "stale"})))
	if _, ok := blobs.blobs[clip]; !ok {
		t.Fatal("withdrawing version 2 deleted a blob only version 1, withdrawn before, named: an upload checked for the next version is gone")
	}
	h.ok(h.svc.Publish(h.ctx(), id, manifestInput("d4", blobs.put(id, map[string]string{"index.html": "five"}), domain.Withdrawal{Version: 1, Reason: "again"})))
	if _, ok := blobs.blobs[clip]; ok {
		t.Fatal("withdrawing version 1 again left the blob only it names")
	}
}
