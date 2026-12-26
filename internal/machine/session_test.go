package machine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type sessionDesk struct {
	files map[string]string
	upErr *wire.Error
	block bool
	blobs *memBlobs
}

func (d *sessionDesk) serve(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op == wire.KindSessionScan {
		return d.scan(ctx, out.(*wire.SessionScanned))
	}
	if d.upErr != nil {
		return nil, d.upErr
	}
	for _, p := range body.(wire.SessionUpload).Puts {
		d.blobs.put(strings.TrimPrefix(p.URL, "mem:"), d.files[p.Path])
	}
	return nopStream{}, nil
}

func (d *sessionDesk) scan(ctx context.Context, got *wire.SessionScanned) (Stream, error) {
	if d.block {
		<-ctx.Done()
		return nil, fmt.Errorf("scan: %w", ctx.Err())
	}
	for p, b := range d.files {
		got.Files = append(got.Files, wire.SharedFile{Path: p, Size: int64(len(b)), SHA256: domain.BlobSum(sha256.Sum256([]byte(b))).String()})
	}
	return nopStream{}, nil
}

type memBlobs struct {
	mu sync.Mutex
	m  map[string]string
}

func (b *memBlobs) put(key, body string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]string{}
	}
	b.m[key] = body
}

func (b *memBlobs) Get(_ context.Context, key string, _ domain.BlobRange) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, ok := b.m[key]
	if !ok {
		return nil, domain.ErrBlobAbsent
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

func (b *memBlobs) Head(context.Context, string) (domain.BlobInfo, error) {
	return domain.BlobInfo{}, nil
}

func (b *memBlobs) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.m, key)
	return nil
}

func (b *memBlobs) PresignPut(_ context.Context, key string, _ int64, _ domain.BlobSum, _ time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{URL: "mem:" + key}, nil
}

type keptSessions struct {
	mu sync.Mutex
	m  map[domain.TaskID]domain.SavedSession
}

func (k *keptSessions) keep(_ context.Context, s domain.SavedSession) (domain.SavedSession, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[domain.TaskID]domain.SavedSession{}
	}
	was, had := k.m[s.Task]
	k.m[s.Task] = s
	return was, had, nil
}

type sessionRig struct {
	*keepRig
	desk  *sessionDesk
	kept  *keptSessions
	blobs *memBlobs
}

func newSessionRig(t *testing.T, files map[string]string) sessionRig {
	t.Helper()
	k := newKeepRig(t)
	k.h.proto = wire.Proto
	store := &memBlobs{}
	r := sessionRig{keepRig: k, desk: &sessionDesk{files: files, blobs: store}, kept: &keptSessions{}, blobs: store}
	k.link.desk = r.desk
	k.h.c.cfg.Sessions = &Sessions{Blobs: store, Keep: r.kept.keep}
	k.taskOn("t1")
	k.end("t1")
	k.clock.Advance(window)
	return r
}

func (r sessionRig) blob(path string) (string, error) {
	r.blobs.mu.Lock()
	defer r.blobs.mu.Unlock()
	body, ok := r.blobs.m[domain.SessionBlobKey("t1", path)]
	if !ok {
		return "", domain.ErrBlobAbsent
	}
	return body, nil
}

func (r sessionRig) notSaved() []string {
	var out []string
	for _, row := range r.mem.Events("t1") {
		if row.Kind == domain.KindNote && strings.Contains(string(row.Data), domain.PhaseSessionNotSaved) {
			out = append(out, string(row.Data))
		}
	}
	return out
}

func (r sessionRig) wantSaved(t *testing.T, path, body string) {
	t.Helper()
	got, ok := r.kept.m["t1"]
	if !ok || len(got.Files) != 1 || got.Files[0].Path != path || got.Run != 1 {
		t.Fatalf("the task's saved session is %+v, want %s alone, of run 1", got, path)
	}
	if held, err := r.blob(path); err != nil || held != body {
		t.Fatalf("the store holds %q, %v, want %q", held, err, body)
	}
}

func (r sessionRig) opsBefore(op, then wire.Kind) bool {
	r.link.mu.Lock()
	defer r.link.mu.Unlock()
	i, j := slices.Index(r.link.ops, op), slices.Index(r.link.ops, then)
	return i >= 0 && j > i
}

func TestAReleaseSavesTheAgentsSessionFirstAndASecondSaveReplacesTheFirst(t *testing.T) {
	r := newSessionRig(t, map[string]string{"projects/-workspace/a.jsonl": "turn 1\n"})
	r.reconcile()
	if !r.opsBefore(wire.KindSessionUpload, wire.KindTaskRelease) {
		t.Fatalf("ops %v, want the session uploaded before the release", r.link.ops)
	}
	r.wantSaved(t, "projects/-workspace/a.jsonl", "turn 1\n")
	r.desk.files = map[string]string{"projects/-workspace/b.jsonl": "turn 1\nturn 2\n"}
	r.reconcile()
	r.wantSaved(t, "projects/-workspace/b.jsonl", "turn 1\nturn 2\n")
	if _, err := r.blob("projects/-workspace/a.jsonl"); !errors.Is(err, domain.ErrBlobAbsent) {
		t.Fatalf("the first save's file is still stored: %v", err)
	}
	if n := len(r.notSaved()); n != 0 {
		t.Fatalf("%d notes that the session was not saved", n)
	}
}

func TestASessionOverTheCapIsNotSavedAndTheRowsSaySoOnce(t *testing.T) {
	r := newSessionRig(t, map[string]string{"big.jsonl": strings.Repeat("x", domain.MaxSessionBytes+1)})
	r.reconcile()
	r.reconcile()
	if n := r.link.count(wire.KindSessionUpload); n != 0 || len(r.kept.m) != 0 {
		t.Fatalf("%d uploads and records %+v of a session over the cap", n, r.kept.m)
	}
	if len(r.link.rels) != 2 {
		t.Fatalf("released %v, want the release sent on each tick", r.link.rels)
	}
	notes := r.notSaved()
	if len(notes) != 1 || !strings.Contains(notes[0], "32.0 MiB, over the 32 MiB moor saves") {
		t.Fatalf("notes %q, want one that names the size and the cap", notes)
	}
}

func TestAFailedOrSlowSaveStillReleasesAndTheRowsSaySo(t *testing.T) {
	for name, set := range map[string]func(*sessionRig){
		"failed": func(r *sessionRig) {
			r.desk.upErr = &wire.Error{Code: wire.CodeRefused, Msg: "the blob store refused it"}
		},
		"slow": func(r *sessionRig) { r.desk.block = true; r.h.c.cfg.Sessions.Wait = 50 * time.Millisecond },
	} {
		t.Run(name, func(t *testing.T) {
			r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
			set(&r)
			at := time.Now()
			r.reconcile()
			if took := time.Since(at); len(r.link.rels) != 1 || took > 5*time.Second {
				t.Fatalf("released %v after %v, want one release", r.link.rels, took)
			}
			if notes := r.notSaved(); len(notes) != 1 || len(r.kept.m) != 0 {
				t.Fatalf("notes %q and records %+v, want one note and no record", notes, r.kept.m)
			}
		})
	}
}

func TestAReopenBeforeTheReleaseSavesTheSessionBeforeTheOldContainersGo(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	line := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "go on", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart}
	if _, err := r.svc.Reopen(context.Background(), "t1", line); err != nil {
		t.Fatal(err)
	}
	r.reconcile()
	if !r.opsBefore(wire.KindSessionUpload, wire.KindTaskStop) || len(r.kept.m) != 1 {
		t.Fatalf("ops %v and records %+v, want the session saved before the stop", r.link.ops, r.kept.m)
	}
}

func TestAnOlderRunnerIsAskedForNoSession(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.h.proto = wire.ProtoHandover
	r.reconcile()
	if n := r.link.count(wire.KindSessionScan); n != 0 || len(r.link.rels) != 1 || len(r.notSaved()) != 0 {
		t.Fatalf("%d scans, released %v, notes %q", n, r.link.rels, r.notSaved())
	}
}
