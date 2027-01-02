package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCH stands in for cloud-hypervisor's API: it records each call, and vm.snapshot writes a guest's files.
type fakeCH struct {
	api      string
	mu       sync.Mutex
	calls    []string
	onResume func()
}

func newFakeCH(t *testing.T) *fakeCH {
	t.Helper()
	f := &fakeCH{api: filepath.Join(t.TempDir(), "ch.sock")}
	ln, err := net.Listen("unix", f.api)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/")
		f.mu.Lock()
		f.calls = append(f.calls, name)
		f.mu.Unlock()
		switch name {
		case "vm.snapshot":
			var body struct {
				Dest string `json:"destination_url"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			dir := strings.TrimPrefix(body.Dest, "file://")
			_ = os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"vm":"state"}`), 0o600)
			_ = os.WriteFile(filepath.Join(dir, "memory-ranges"), bytes.Repeat([]byte("guest ram "), 100000), 0o600)
		case "vm.resume":
			if f.onResume != nil {
				f.onResume()
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f
}

func (f *fakeCH) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func has(calls []string, name string) bool {
	for _, c := range calls {
		if c == name {
			return true
		}
	}
	return false
}

func needZstd(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("no zstd binary")
	}
}

var testMeta = snapMeta{CH: "cloud-hypervisor v53.0", Guest: "1@2,3@4", Memory: "4096M", CPUs: 2, Shape: vmShape}

func hibernationIn(t *testing.T, ch *fakeCH, deadline time.Duration) hibernation {
	t.Helper()
	return hibernation{
		dir: t.TempDir(), scratch: t.TempDir(), api: ch.api, pid: os.Getpid(), memory: 1 << 20, meta: testMeta,
		deadline: time.Now().Add(deadline), log: io.Discard,
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestOnTimeProjectsTheCopyAgainstTheDeadline(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, c := range []struct {
		name        string
		left        time.Duration
		done, total int64
		spent       time.Duration
		want        bool
	}{
		{"prior pace fits", 60 * time.Second, 0, 4 << 30, 0, true},
		{"prior pace past the deadline", 10 * time.Second, 0, 4 << 30, 0, false},
		{"slow measured pace past the deadline", 60 * time.Second, 40 << 20, 4 << 30, 10 * time.Second, false},
		{"fast measured pace fits", 20 * time.Second, 2 << 30, 4 << 30, 5 * time.Second, true},
	} {
		if got := onTime(now, now.Add(c.left), c.done, c.total, c.spent); got != c.want {
			t.Errorf("%s: onTime = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestHibernateThenRestoreBringsBackTheSameGuest(t *testing.T) {
	t.Parallel()
	needZstd(t)
	ch := newFakeCH(t)
	h := hibernationIn(t, ch, time.Minute)
	if err := h.hibernate(); err != nil {
		t.Fatalf("hibernate: %v", err)
	}
	if exists(snapDir(h.dir)+".part") || !exists(filepath.Join(snapDir(h.dir), "memory-ranges.zst")) {
		t.Fatal("want a whole snap and no snap.part")
	}
	if ok, why := chooseStart(h.dir, testMeta); !ok {
		t.Fatalf("chooseStart: cold boot, %s", why)
	}
	var snapAtResume bool
	ch.onResume = func() { snapAtResume = exists(snapDir(h.dir)) }
	var mem []byte
	vm, err := restore(h.dir, t.TempDir(), ch.api, func(src string) (*exec.Cmd, error) {
		mem, _ = os.ReadFile(filepath.Join(src, "memory-ranges"))
		cmd := exec.Command("sleep", "30")
		return cmd, cmd.Start()
	}, io.Discard)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	_ = vm.Process.Kill()
	_ = vm.Wait()
	if !bytes.Equal(mem, bytes.Repeat([]byte("guest ram "), 100000)) {
		t.Fatalf("restored memory is %d bytes, not the snapshot's", len(mem))
	}
	if !has(ch.called(), "vm.resume") || snapAtResume || exists(snapDir(h.dir)) {
		t.Fatalf("calls %v, snap at resume %v: want the snapshot gone before the guest resumes", ch.called(), snapAtResume)
	}
}

func TestHibernateAbandonsWhenTheCopyCannotMakeTheDeadline(t *testing.T) {
	t.Parallel()
	ch := newFakeCH(t)
	h := hibernationIn(t, ch, 5*time.Second)
	h.memory = 4 << 30
	if err := h.hibernate(); !errors.Is(err, errOutOfTime) {
		t.Fatalf("hibernate: %v, want out of time", err)
	}
	if exists(snapDir(h.dir)) || exists(snapDir(h.dir)+".part") {
		t.Fatal("an abandoned hibernation left a snapshot")
	}
	if calls := ch.called(); has(calls, "vm.pause") || has(calls, "vm.snapshot") {
		t.Fatalf("calls %v: want the guest left running for its power off", calls)
	}
	if ok, why := chooseStart(h.dir, testMeta); ok || why != reasonTime {
		t.Fatalf("chooseStart = %v, %q: want a cold boot for time", ok, why)
	}
}

func TestChooseStart(t *testing.T) {
	t.Parallel()
	snap := func(t *testing.T, m snapMeta) string {
		dir := t.TempDir()
		_ = os.MkdirAll(snapDir(dir), 0o700)
		b, _ := json.Marshal(m)
		_ = os.WriteFile(filepath.Join(snapDir(dir), "meta.json"), b, 0o600)
		return dir
	}
	t.Run("no snapshot", func(t *testing.T) {
		if ok, why := chooseStart(t.TempDir(), testMeta); ok || why != reasonNoSnap {
			t.Fatalf("got %v, %q", ok, why)
		}
	})
	t.Run("version mismatch deletes the snapshot", func(t *testing.T) {
		other := testMeta
		other.CH = "cloud-hypervisor v54.0"
		dir := snap(t, other)
		if ok, why := chooseStart(dir, testMeta); ok || why != reasonMismatch || exists(snapDir(dir)) {
			t.Fatalf("got %v, %q, snap kept %v", ok, why, exists(snapDir(dir)))
		}
	})
	t.Run("a matching snapshot restores", func(t *testing.T) {
		if ok, why := chooseStart(snap(t, testMeta), testMeta); !ok {
			t.Fatalf("cold boot: %q", why)
		}
	})
}

func TestChooseStartNeverRestoresAHalfWrittenSnapshot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	part := snapDir(dir) + ".part"
	_ = os.MkdirAll(part, 0o700)
	b, _ := json.Marshal(testMeta)
	_ = os.WriteFile(filepath.Join(part, "meta.json"), b, 0o600)
	if ok, why := chooseStart(dir, testMeta); ok || why != reasonNoSnap || exists(part) {
		t.Fatalf("got %v, %q, snap.part kept %v", ok, why, exists(part))
	}
}
