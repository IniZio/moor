package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeGuest is a VM and its moor-init: resize-disk changes its device, and resize2fs grows its filesystem to that.
type fakeGuest struct {
	mu               sync.Mutex
	device, fs       int64
	resizes, resize2 int
	failResize2fs    int
	stuck            bool          // resize2fs answers but changes nothing
	hold             int           // the port that answers only once let closes
	let, held        chan struct{} // held gets a word when hold is asked
	trims            int
}

func (f *fakeGuest) answer(port int) string {
	if f.hold == port {
		f.held <- struct{}{}
		<-f.let
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch port {
	case statPort:
		return fmt.Sprintf("4096/%d/%d\n%d\n", f.fs/4096, f.fs/8192, f.device/512)
	case resizePort:
		f.resize2++
		if f.failResize2fs > 0 {
			f.failResize2fs--
			return "resize2fs: busy\n"
		}
		if !f.stuck {
			f.fs = f.device
		}
		return "resized\n"
	case trimPort:
		f.trims++
		return "trimmed\n"
	}
	return ""
}

func (f *fakeGuest) get() (device, fs int64, resizes, resize2 int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.device, f.fs, f.resizes, f.resize2
}

func (f *fakeGuest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID   string `json:"id"`
		Size int64  `json:"desired_size"`
	}
	if r.Method != http.MethodPut || r.URL.Path != "/api/v1/vm.resize-disk" || json.NewDecoder(r.Body).Decode(&body) != nil || body.ID != diskID || body.Size%4096 != 0 {
		http.Error(w, "bad resize", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.device = body.Size
	f.resizes++
	f.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// boot gives the grower of a VM whose disk file has fileSize bytes and may grow to size.
func (f *fakeGuest) boot(t *testing.T, fileSize, size int64) grower {
	t.Helper()
	dir := t.TempDir()
	g := grower{api: filepath.Join(dir, "ch.sock"), vsock: filepath.Join(dir, "vsock.sock"), dir: dir, disk: filepath.Join(dir, "rootfs.ext4"), size: size, log: io.Discard}
	if err := os.WriteFile(g.disk, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(g.disk, fileSize); err != nil {
		t.Fatal(err)
	}
	api, err := net.Listen("unix", g.api)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: f}
	go func() { _ = srv.Serve(api) }()
	t.Cleanup(func() { _ = srv.Close() })
	vs, err := net.Listen("unix", g.vsock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vs.Close() })
	go func() {
		for {
			c, err := vs.Accept()
			if err != nil {
				return
			}
			go func() {
				line, _ := bufio.NewReader(c).ReadString('\n')
				var port int
				_, _ = fmt.Sscanf(line, "CONNECT %d", &port)
				_, _ = io.WriteString(c, "OK 1\n"+f.answer(port))
				_ = c.Close()
			}()
		}
	}()
	return g
}

const mib = int64(1) << 20

func TestGrowGivesTheGuestTheClaimsNewRoom(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ file, size int64 }{
		"the claim grew": {100 * mib, 200*mib + 100},
		"the file grew before a stop or the snapshot": {200 * mib, 0},
	} {
		f := &fakeGuest{device: 100 * mib, fs: 100 * mib}
		g := f.boot(t, c.file, c.size)
		if c.size == 0 {
			g.size = 1 // no more room than the file has
		}
		if err := g.grow(t.Context()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		st, err := os.Stat(g.disk)
		if err != nil {
			t.Fatal(err)
		}
		if device, fs, _, _ := f.get(); st.Size() != 200*mib || device != st.Size() || fs != st.Size() {
			t.Errorf("%s: file %d, device %d, filesystem %d: want all 200 MiB", name, st.Size(), device, fs)
		}
	}
}

func TestGrowNeverShrinksADisk(t *testing.T) {
	t.Parallel()
	f := &fakeGuest{device: 200 * mib, fs: 200 * mib}
	g := f.boot(t, 200*mib, 100*mib)
	if err := g.grow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if device, _, resizes, _ := f.get(); device != 200*mib || resizes != 0 {
		t.Errorf("device %d after %d resizes, want it left at 200 MiB", device, resizes)
	}
}

func TestTheLoopFinishesAFailedGrowAndThenRests(t *testing.T) {
	t.Parallel()
	f := &fakeGuest{device: 100 * mib, fs: 100 * mib, failResize2fs: growPatient + 1}
	g := f.boot(t, 100*mib, 200*mib)
	var log bytes.Buffer
	g.log = &log
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { g.loop(ctx, time.Millisecond, time.Millisecond); close(ended) }()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if _, fs, _, _ := f.get(); fs == 200*mib {
			break
		}
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop outlived its context")
	}
	if _, fs, _, resize2 := f.get(); fs != 200*mib || resize2 != growPatient+2 {
		t.Errorf("filesystem %d after %d resize2fs, want 200 MiB after %d and then none", fs, resize2, growPatient+2)
	}
	if n := strings.Count(log.String(), "still trying"); n != 1 {
		t.Errorf("the failure was said %d times in\n%s", n, log.String())
	}
}

// holding boots a guest of 100 MiB that may grow to 200 and that answers on port only once let closes.
func holding(t *testing.T, port int) (*fakeGuest, grower) {
	t.Helper()
	f := &fakeGuest{device: 100 * mib, fs: 100 * mib, hold: port, let: make(chan struct{}), held: make(chan struct{}, 9)}
	return f, f.boot(t, 100*mib, 200*mib)
}

func TestAGrowWaitsForATrim(t *testing.T) {
	t.Parallel()
	f, g := holding(t, trimPort)
	trimmed, grown := make(chan error, 1), make(chan error, 1)
	go func() { guest, _ := trim(t.Context(), g.vsock, g.dir, io.Discard); trimmed <- guest }()
	<-f.held
	go func() { grown <- g.grow(t.Context()) }()
	time.Sleep(300 * time.Millisecond)
	if device, _, _, resize2 := f.get(); device != 100*mib || resize2 != 0 {
		t.Errorf("device %d after %d resize2fs during a trim", device, resize2)
	}
	close(f.let)
	if err := errors.Join(<-trimmed, <-grown); err != nil {
		t.Fatal(err)
	}
	if _, fs, _, _ := f.get(); fs != 200*mib {
		t.Errorf("filesystem %d after the trim ended, want 200 MiB", fs)
	}
}

func TestATrimWaitsForAGrow(t *testing.T) {
	t.Parallel()
	f, g := holding(t, resizePort)
	trimmed, grown := make(chan error, 1), make(chan error, 1)
	go func() { grown <- g.grow(t.Context()) }()
	<-f.held
	go func() { guest, _ := trim(t.Context(), g.vsock, g.dir, io.Discard); trimmed <- guest }()
	time.Sleep(300 * time.Millisecond)
	f.mu.Lock()
	if f.trims != 0 {
		t.Error("the guest trimmed during a grow")
	}
	f.mu.Unlock()
	close(f.let)
	if err := errors.Join(<-trimmed, <-grown); err != nil {
		t.Fatal(err)
	}
}

func TestATrimDoesNotDelayAStop(t *testing.T) {
	t.Parallel()
	f, g := holding(t, trimPort)
	defer close(f.let)
	go func() { _, _ = trim(t.Context(), g.vsock, g.dir, io.Discard) }()
	<-f.held
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { g.loop(ctx, time.Millisecond, time.Millisecond); close(ended) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("a stop waits for the trim")
	}
}

func TestAStopWaitsForTheGrowUnderWay(t *testing.T) {
	t.Parallel()
	f, g := holding(t, statPort)
	ctx, cancel := context.WithCancel(t.Context())
	ended := g.start(ctx)
	<-f.held
	f.mu.Lock()
	f.hold = 0
	f.mu.Unlock()
	cancel()
	close(f.let)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop outlived its context")
	}
}

func TestAPassIsDoneOnlyOnceTheGuestHasTheRoom(t *testing.T) {
	t.Parallel()
	f := &fakeGuest{device: 100 * mib, fs: 100 * mib, stuck: true}
	g := f.boot(t, 100*mib, 200*mib)
	if grown, err := g.pass(t.Context(), 7); err == nil || grown != 7 {
		t.Errorf("a guest left small: pass %d, %v, want 7 and an error", grown, err)
	}
	f.mu.Lock()
	f.stuck = false
	f.mu.Unlock()
	if grown, err := g.pass(t.Context(), 7); err != nil || grown == 7 {
		t.Errorf("a grown guest: pass %d, %v", grown, err)
	}
	g.size = 0
	if err := g.reached(200*mib, 200*mib); err == nil {
		t.Error("a disk smaller than the claim's room counts as done")
	}
}

func TestRoomCountsAFreshHole(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var lost int64
	for range 5 { // another writer may take room meanwhile
		f, err := os.Create(filepath.Join(dir, "rootfs.ext4"))
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Fallocate(int(f.Fd()), 0, 0, 256*mib); err != nil {
			t.Skip("no fallocate here:", err)
		}
		before, err := volumeRoom(dir, f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Fallocate(int(f.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE, 0, 256*mib); err != nil {
			t.Skip("no holes here:", err)
		}
		after, err := volumeRoom(dir, f.Name())
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if lost = before - after; lost < 128*mib {
			return
		}
	}
	t.Errorf("%d MiB of fresh holes are missing from the room", lost/mib)
}

func TestAStoppingVMIsNotResized(t *testing.T) {
	t.Parallel()
	f := &fakeGuest{device: 100 * mib, fs: 100 * mib}
	g := f.boot(t, 100*mib, 200*mib)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := g.grow(ctx); err == nil {
		t.Error("grow while stopping: want an error")
	}
	if _, _, resizes, resize2 := f.get(); resizes != 0 || resize2 != 0 {
		t.Errorf("%d resize-disk and %d resize2fs while stopping", resizes, resize2)
	}
}

func TestDiskTellsTheGuestsDisk(t *testing.T) {
	t.Parallel()
	f := &fakeGuest{device: 100 * mib, fs: 80 * mib}
	g := f.boot(t, 100*mib, 0)
	var out bytes.Buffer
	if err := tellDisk(g.vsock, g.dir, &out); err != nil {
		t.Fatal(err)
	}
	var got map[string]int64
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("%q: %v, want one JSON line", out.String(), err)
	}
	if got["size"] != 80*mib || got["free"] != 40*mib || got["volume"] <= 0 {
		t.Errorf("got %v", got)
	}
	if _, _, resizes, resize2 := f.get(); resizes+resize2 != 0 {
		t.Error("disk changed the VM")
	}
}

func TestDiskFailsWhenTheGuestDoesNotAnswer(t *testing.T) {
	t.Parallel()
	end := make(chan struct{})
	t.Cleanup(func() { close(end) })
	start := time.Now()
	for name, sock := range map[string]string{
		"silent":  fakeVsockOn(t, statPort, func(net.Conn) { <-end }),
		"refuses": fakeVsockOn(t, 1, func(net.Conn) {}),
		"absent":  filepath.Join(t.TempDir(), "absent.sock"),
	} {
		var out bytes.Buffer
		if err := tellDisk(sock, t.TempDir(), &out); err == nil || out.Len() > 0 {
			t.Errorf("%s guest: error %v, output %q", name, err, out.String())
		}
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestUnknownWordsAreRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"disc", "-memory", "1M"}, "moor-vmhost: unknown command \"disc\": want ready, trim, disk, or flags to run the VM\n"},
		{[]string{""}, "moor-vmhost: unknown command \"\": want ready, trim, disk, or flags to run the VM\n"},
		{[]string{"-memory", "1M", "disk"}, "moor-vmhost: unknown argument \"disk\"\n"},
	} {
		var out, log bytes.Buffer
		if code := run(c.args, &out, &log); code != 1 || log.String() != c.want || out.Len() > 0 {
			t.Errorf("%q: exit %d, said %q, want %q", c.args, code, log.String(), c.want)
		}
	}
}
