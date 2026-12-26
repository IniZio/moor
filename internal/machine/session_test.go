package machine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// sessionDesk is a runner's desk as a session save sees it, answering beside the tick.
type sessionDesk struct {
	mu    sync.Mutex
	files map[string]string
	upErr *wire.Error
	// failAt, when set, fails the upload at that put, after the puts before it landed.
	failAt int
	// gate, when set, holds each scan until it closes.
	gate chan struct{}
	// refuseAfter, when set, refuses each scan after that many, as a runner that let the launch go.
	refuseAfter int
	scans       int
	blobs       *memBlobs
}

func (d *sessionDesk) serve(ctx context.Context, op wire.Kind, body, out any) (Stream, error) {
	if op == wire.KindSessionScan {
		return d.scan(ctx, out.(*wire.SessionScanned))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.upErr != nil {
		return nil, d.upErr
	}
	for i, p := range body.(wire.SessionUpload).Puts {
		if i+1 == d.failAt {
			return nil, &wire.Error{Code: wire.CodeRefused, Msg: "PUT " + p.URL + ": 500 Internal Server Error"}
		}
		d.blobs.put(strings.TrimPrefix(p.URL, "mem:"), d.files[p.Path])
	}
	return nopStream{}, nil
}

func (d *sessionDesk) scan(ctx context.Context, got *wire.SessionScanned) (Stream, error) {
	d.mu.Lock()
	gate := d.gate
	d.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, fmt.Errorf("scan: %w", ctx.Err())
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.scans++
	if d.refuseAfter > 0 && d.scans > d.refuseAfter {
		return nil, &wire.Error{Code: wire.CodeRefused, Msg: "the host does not run this launch of the task"}
	}
	for p, b := range d.files {
		got.Files = append(got.Files, wire.SharedFile{Path: p, Size: int64(len(b)), SHA256: domain.BlobSum(sha256.Sum256([]byte(b))).String()})
	}
	return nopStream{}, nil
}

func (d *sessionDesk) set(files map[string]string, failAt int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files, d.failAt = files, failAt
}

func (d *sessionDesk) scanned() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.scans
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

func (b *memBlobs) PresignGet(_ context.Context, key string, _ time.Duration) (domain.BlobUpload, error) {
	return domain.BlobUpload{URL: "mem:" + key}, nil
}

type keptSessions struct {
	mu sync.Mutex
	m  map[domain.TaskID]domain.SavedSession
}

// keep writes the record unless it holds a newer run's, as the store does.
func (k *keptSessions) keep(_ context.Context, s domain.SavedSession) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[domain.TaskID]domain.SavedSession{}
	}
	if was, had := k.m[s.Task]; had && was.Run > s.Run {
		return false, nil
	}
	k.m[s.Task] = s
	return true, nil
}

// held is the stored bytes the record's file names.
func (r sessionRig) held(f domain.SessionFile) string {
	r.blobs.mu.Lock()
	defer r.blobs.mu.Unlock()
	return r.blobs.m[domain.SessionBlobKey("t1", f.Sum)]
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

// settle waits for the saves the ticks started.
func (r sessionRig) settle() { r.h.wg.Wait() }

func (r sessionRig) record(id domain.TaskID) (domain.SavedSession, bool) {
	r.kept.mu.Lock()
	defer r.kept.mu.Unlock()
	s, ok := r.kept.m[id]
	return s, ok
}

func (r sessionRig) notSaved(id domain.TaskID) []string {
	var out []string
	for _, row := range r.mem.Events(id) {
		if row.Kind == domain.KindNote && strings.Contains(string(row.Data), domain.PhaseSessionNotSaved) {
			out = append(out, string(row.Data))
		}
	}
	return out
}

// uploadsThenReleases says each of n launches had its session uploaded, and every upload came before the first release.
func (r sessionRig) uploadsThenReleases(n int) bool {
	r.link.mu.Lock()
	defer r.link.mu.Unlock()
	last, first := -1, slices.Index(r.link.ops, wire.KindTaskRelease)
	ups := 0
	for i, op := range r.link.ops {
		if op == wire.KindSessionUpload {
			last, ups = i, ups+1
		}
	}
	return ups == n && first > last && len(r.link.rels) == n
}

func (r sessionRig) opsBefore(op, then wire.Kind) bool {
	r.link.mu.Lock()
	defer r.link.mu.Unlock()
	i, j := slices.Index(r.link.ops, op), slices.Index(r.link.ops, then)
	return i >= 0 && j > i
}

func TestATickWithTwoReleasesAndABlockedSaveReturnsAtOnceAndTheReleasesFollowTheSaves(t *testing.T) {
	r := newSessionRig(t, map[string]string{"projects/-workspace/a.jsonl": "turn 1\n"})
	r.taskOn("t2")
	r.end("t2")
	r.clock.Advance(window)
	r.desk.gate = make(chan struct{})
	ticked := make(chan error, 1)
	go func() { ticked <- r.h.reconcile(context.Background()) }()
	select {
	case err := <-ticked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(r.desk.gate)
		t.Fatal("the tick waited on the session saves")
	}
	if len(r.link.rels) != 0 {
		t.Fatalf("released %v while their sessions were being saved", r.link.rels)
	}
	close(r.desk.gate)
	r.settle()
	r.reconcile()
	if !r.uploadsThenReleases(2) {
		t.Fatalf("ops %v, released %v: want both sessions uploaded, then both released", r.link.ops, r.link.rels)
	}
	for _, id := range []domain.TaskID{"t1", "t2"} {
		if _, ok := r.record(id); !ok {
			t.Errorf("%s has no saved session", id)
		}
	}
}

func TestAResentReleaseSavesNothingAgainAndNotesNothing(t *testing.T) {
	r := newSessionRig(t, map[string]string{"projects/-workspace/a.jsonl": "turn 1\n"})
	r.desk.refuseAfter = 1
	for range 3 {
		r.reconcile()
		r.settle()
	}
	if n := r.desk.scanned(); n != 1 {
		t.Fatalf("the session was scanned %d times, want once", n)
	}
	if notes := r.notSaved("t1"); len(notes) != 0 {
		t.Fatalf("notes %q on a task whose session was saved", notes)
	}
	if _, ok := r.record("t1"); !ok || len(r.link.rels) < 2 {
		t.Fatalf("saved %v, released %v: want the session saved and the release sent again", ok, r.link.rels)
	}
}

func TestAFailedLaterSaveLeavesTheRecordAndEveryByteOfTheEarlierSave(t *testing.T) {
	first := map[string]string{"projects/-workspace/a.jsonl": "turn 1\n", "projects/-workspace/b.jsonl": "aside 1\n"}
	r := newSessionRig(t, first)
	ctx := context.Background()
	task := r.load("t1")
	r.h.saveSession(ctx, task, wire.Fence{Task: "t1", Run: 1})
	was, ok := r.record("t1")
	if !ok {
		t.Fatal("the first save kept no record")
	}
	r.desk.set(map[string]string{"projects/-workspace/a.jsonl": "turn 1\nturn 2\n", "projects/-workspace/b.jsonl": "aside 2\n"}, 2)
	r.h.saveSession(ctx, task, wire.Fence{Task: "t1", Run: 2})
	got, _ := r.record("t1")
	if !reflect.DeepEqual(got, was) {
		t.Fatalf("the record is %+v after a failed save, want the first save's %+v", got, was)
	}
	for _, f := range got.Files {
		if held := r.held(f); held != first[f.Path] || domain.BlobSum(sha256.Sum256([]byte(held))) != f.Sum {
			t.Errorf("the record names %s, whose stored bytes are %q, want the first save's %q", f.Path, held, first[f.Path])
		}
	}
}

func TestASessionOverTheCapIsNotSavedAndTheRowsSaySoOnce(t *testing.T) {
	r := newSessionRig(t, map[string]string{"big.jsonl": strings.Repeat("x", domain.MaxSessionBytes+1)})
	for range 3 {
		r.reconcile()
		r.settle()
	}
	if n := r.link.count(wire.KindSessionUpload); n != 0 || len(r.kept.m) != 0 || r.desk.scanned() != 1 {
		t.Fatalf("%d uploads, %d scans and records %+v of a session over the cap", n, r.desk.scanned(), r.kept.m)
	}
	if len(r.link.rels) != 2 {
		t.Fatalf("released %v, want the release on each tick after the save gave up", r.link.rels)
	}
	notes := r.notSaved("t1")
	if len(notes) != 1 || !strings.Contains(notes[0], "32.0 MiB, over the 32 MiB moor saves") {
		t.Fatalf("notes %q, want one that names the size and the cap", notes)
	}
}

func TestAFailedSaveStillReleasesAndTheRowSaysSoInWordsNotTheWireError(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.desk.upErr = &wire.Error{Code: wire.CodeRefused, Msg: "PUT http://blobs:9000/moor/sessions: 403 SignatureDoesNotMatch"}
	r.reconcile()
	r.settle()
	r.reconcile()
	if len(r.link.rels) != 1 {
		t.Fatalf("released %v, want one release", r.link.rels)
	}
	notes := r.notSaved("t1")
	if len(notes) != 1 || len(r.kept.m) != 0 {
		t.Fatalf("notes %q and records %+v, want one note and no record", notes, r.kept.m)
	}
	if strings.Contains(notes[0], "SignatureDoesNotMatch") || strings.Contains(notes[0], "session.upload") {
		t.Fatalf("the note %q shows the wire error", notes[0])
	}
}

func TestAReopenBeforeTheReleaseSavesTheSessionBeforeTheOldContainersGo(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	line := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "go on", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart}
	if _, err := r.svc.Reopen(context.Background(), "t1", line); err != nil {
		t.Fatal(err)
	}
	r.reconcile()
	r.settle()
	r.reconcile()
	if !r.opsBefore(wire.KindSessionUpload, wire.KindTaskStop) || len(r.kept.m) != 1 {
		t.Fatalf("ops %v and records %+v, want the session saved before the stop", r.link.ops, r.kept.m)
	}
}

func TestAnOlderRunnerIsAskedForNoSession(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.h.proto = wire.ProtoHandover
	r.reconcile()
	if n := r.link.count(wire.KindSessionScan); n != 0 || len(r.link.rels) != 1 || len(r.notSaved("t1")) != 0 {
		t.Fatalf("%d scans, released %v, notes %q", n, r.link.rels, r.notSaved("t1"))
	}
}

// tickAtOnce runs one tick and fails the test if it waits on a save.
func (r sessionRig) tickAtOnce(t *testing.T) {
	t.Helper()
	ticked := make(chan error, 1)
	go func() { ticked <- r.h.reconcile(context.Background()) }()
	select {
	case err := <-ticked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(r.desk.gate)
		t.Fatal("the tick waited on the session save")
	}
}

func TestATaskClaimedElsewhereDuringTheReleaseSaveIsStoppedOnlyAfterTheSave(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.desk.gate = make(chan struct{})
	r.tickAtOnce(t)
	ctx := context.Background()
	line := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "go on", Source: domain.SourceTyped, ID: "l1", Held: domain.HeldStart}
	if _, err := r.svc.Reopen(ctx, "t1", line); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Report(ctx, "t1", task.Report{Kind: task.SlotTaken, Runner: "r2"}); err != nil {
		t.Fatal(err)
	}
	r.tickAtOnce(t)
	if n := r.link.count(wire.KindTaskStop); n != 0 {
		close(r.desk.gate)
		t.Fatalf("stopped the launch %d times while its session was being saved", n)
	}
	close(r.desk.gate)
	r.settle()
	r.reconcile()
	if !r.opsBefore(wire.KindSessionUpload, wire.KindTaskStop) || len(r.kept.m) != 1 {
		t.Fatalf("ops %v and records %+v, want the session saved, then the stop", r.link.ops, r.kept.m)
	}
}

func TestACancelledTaskIsStoppedAtOnceAndNoSessionIsSaved(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.link.held = nil
	r.taskOn("t2")
	if _, err := r.svc.Cancel(context.Background(), "t2"); err != nil {
		t.Fatal(err)
	}
	r.reconcile()
	if n := r.link.count(wire.KindTaskStop); n != 1 || r.desk.scanned() != 0 {
		t.Fatalf("%d stops and %d scans, want the stop on the first tick and no scan", n, r.desk.scanned())
	}
}

func TestASaveCutByTheLinksEndWritesNoRow(t *testing.T) {
	r := newSessionRig(t, map[string]string{"a.jsonl": "turn 1\n"})
	r.link.done = make(chan struct{})
	close(r.link.done)
	r.desk.upErr = &wire.Error{Code: wire.CodeCancelled, Msg: "the link closed"}
	r.h.saveSession(context.Background(), r.load("t1"), wire.Fence{Task: "t1", Run: 1})
	if notes := r.notSaved("t1"); len(notes) != 0 {
		t.Fatalf("notes %q for a save the link's end cut, which the next link makes again", notes)
	}
}
