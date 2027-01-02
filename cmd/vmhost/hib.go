package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A hibernated VM lives on the volume as snap/ (meta.json and zstd files), written as snap.part/ and renamed when whole.
// nosnap says why the last stop left no snapshot; wake.json says what the last start did, for the runner to tell.
const (
	reasonNoSnap   = "no snapshot"
	reasonMismatch = "version mismatch"
	reasonTime     = "snapshot abandoned for time"
	reasonFailed   = "restore failed"
	clockPort      = 2376
	balloonKeep    = 3 << 29
	priorRate      = 100 << 20
)

var errOutOfTime = errors.New(reasonTime)

type snapMeta struct {
	CH     string `json:"ch"`
	Guest  string `json:"guest"`
	Memory string `json:"memory"`
	CPUs   int    `json:"cpus"`
	Shape  string `json:"shape"`
}

// vmShape names how the guest's memory and disk are set up, so a snapshot of another shape cold-boots once.
const vmShape = "prefault,direct,disk-id"

type wake struct {
	Restored bool   `json:"restored"`
	Reason   string `json:"reason,omitempty"`
}

func snapDir(dir string) string { return filepath.Join(dir, "snap") }

func writeWake(dir string, w wake) error {
	b, _ := json.Marshal(w)
	if err := os.WriteFile(filepath.Join(dir, "wake.json"), append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("wake.json: %w", err)
	}
	return nil
}

// chooseStart says whether the volume holds a snapshot want can restore, and why not. It removes any snapshot it will not
// restore, a half written one included, and the last stop's reason.
func chooseStart(dir string, want snapMeta) (bool, string) {
	_ = os.RemoveAll(snapDir(dir) + ".part")
	why := read(filepath.Join(dir, "nosnap"))
	_ = os.Remove(filepath.Join(dir, "nosnap"))
	b, err := os.ReadFile(filepath.Join(snapDir(dir), "meta.json"))
	if err != nil {
		_ = os.RemoveAll(snapDir(dir))
		if why == "" {
			why = reasonNoSnap
		}
		return false, why
	}
	var have snapMeta
	if json.Unmarshal(b, &have) != nil || have != want {
		_ = os.RemoveAll(snapDir(dir))
		return false, reasonMismatch
	}
	return true, ""
}

func currentMeta(cfg config) snapMeta {
	out, _ := exec.Command("cloud-hypervisor", "--version").Output()
	var guest []string
	for _, f := range []string{cfg.kernel, cfg.image} {
		if st, err := os.Stat(f); err == nil {
			guest = append(guest, fmt.Sprintf("%d@%d", st.Size(), st.ModTime().Unix()))
		}
	}
	return snapMeta{CH: strings.TrimSpace(string(out)), Guest: strings.Join(guest, ","), Memory: cfg.memory, CPUs: cfg.cpus, Shape: vmShape}
}

func chAPI(api, method, path, body string) ([]byte, error) {
	c := http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", api)
		},
	}}
	req, err := http.NewRequest(method, "http://localhost/api/v1/"+path, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s: %s: %s", path, resp.Status, bytes.TrimSpace(b))
	}
	return b, nil
}

func put(api, path, body string) error {
	_, err := chAPI(api, http.MethodPut, path, body)
	return err
}

// restore unpacks the snapshot to scratch, has start start cloud-hypervisor from it, removes the snapshot from the
// volume before the guest runs again, and resumes it.
func restore(dir, scratch, api string, start func(src string) (*exec.Cmd, error), log io.Writer) (*exec.Cmd, error) {
	t0 := time.Now()
	src := filepath.Join(scratch, "snap")
	_ = os.RemoveAll(src)
	if err := os.MkdirAll(src, 0o700); err != nil {
		return nil, fmt.Errorf("scratch: %w", err)
	}
	zs, _ := filepath.Glob(filepath.Join(snapDir(dir), "*.zst"))
	for _, z := range zs {
		if err := sh("zstd", "-dqf", "--sparse", z, "-o", filepath.Join(src, strings.TrimSuffix(filepath.Base(z), ".zst"))); err != nil {
			return nil, err
		}
		if err := dropCache(filepath.Join(src, strings.TrimSuffix(filepath.Base(z), ".zst"))); err != nil {
			return nil, err
		}
	}
	t1 := time.Now()
	vm, err := start(src)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*exec.Cmd, error) {
		_ = vm.Process.Kill()
		_ = vm.Wait()
		return nil, err
	}
	if err := waitAPI(api, 2*time.Minute); err != nil {
		return fail(err)
	}
	if err := os.RemoveAll(snapDir(dir)); err != nil {
		return fail(err)
	}
	if err := put(api, "vm.resume", ""); err != nil {
		return fail(err)
	}
	_ = os.RemoveAll(src)
	_, _ = fmt.Fprintf(log, "moor-vmhost: restored, unpack %s, restore %s\n", t1.Sub(t0).Round(time.Millisecond), time.Since(t1).Round(time.Millisecond))
	return vm, nil
}

func waitAPI(api string, d time.Duration) error {
	end := time.Now().Add(d)
	for {
		_, err := chAPI(api, http.MethodGet, "vmm.ping", "")
		if err == nil || time.Now().After(end) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// afterRestore gives the memory the balloon held back and sets the guest clock, which stood still while the VM slept.
func afterRestore(api, vsock string, log io.Writer) {
	if err := put(api, "vm.resize", `{"desired_balloon":0}`); err != nil {
		_, _ = fmt.Fprintln(log, "moor-vmhost: deflate the balloon:", err)
	}
	g, err := dialVsock(vsock, clockPort)
	if err == nil {
		_, err = fmt.Fprintf(g, "%d\n", time.Now().Unix())
		_ = g.Close()
	}
	if err != nil {
		_, _ = fmt.Fprintln(log, "moor-vmhost: set the guest clock:", err)
	}
}

type hibernation struct {
	dir, scratch, api string
	pid               int
	memory            int64
	meta              snapMeta
	deadline          time.Time
	log               io.Writer
}

// hibernate snapshots the VM onto the volume by the deadline, or leaves no snapshot and says why in nosnap. It returns
// nil once snap is whole, and otherwise resumes the VM for a clean power off.
func (h hibernation) hibernate() error {
	t0 := time.Now()
	h.balloon()
	t1 := time.Now()
	_, _ = fmt.Fprintf(h.log, "moor-vmhost: balloon %s\n", t1.Sub(t0).Round(time.Millisecond))
	paused, err := h.snapshot()
	if err == nil {
		return nil
	}
	_ = os.RemoveAll(snapDir(h.dir) + ".part")
	_ = os.RemoveAll(filepath.Join(h.scratch, "snap"))
	why := reasonTime
	if !errors.Is(err, errOutOfTime) {
		why = "snapshot failed: " + err.Error()
	}
	_ = os.WriteFile(filepath.Join(h.dir, "nosnap"), []byte(why+"\n"), 0o600)
	_, _ = fmt.Fprintf(h.log, "moor-vmhost: no snapshot after balloon %s and %s: %v\n", t1.Sub(t0).Round(time.Millisecond), time.Since(t1).Round(time.Millisecond), err)
	if paused {
		if err := put(h.api, "vm.resume", ""); err != nil {
			_, _ = fmt.Fprintln(h.log, "moor-vmhost:", err)
		}
	}
	return err
}

// balloon inflates the guest's balloon to all but balloonKeep of its memory, so the snapshot carries zeros where the
// guest held free pages, and waits until cloud-hypervisor's resident memory stops falling, 30 s or the deadline.
func (h hibernation) balloon() {
	if h.memory <= balloonKeep {
		return
	}
	if err := put(h.api, "vm.resize", fmt.Sprintf(`{"desired_balloon":%d}`, h.memory-balloonKeep)); err != nil {
		_, _ = fmt.Fprintln(h.log, "moor-vmhost: balloon:", err)
		return
	}
	end := time.Now().Add(30 * time.Second)
	if d := h.deadline.Add(-10 * time.Second); d.Before(end) {
		end = d
	}
	last, still := rss(h.pid), 0
	for time.Now().Before(end) && still < 3 {
		time.Sleep(time.Second)
		if now := rss(h.pid); now < last-(16<<20) {
			last, still = now, 0
		} else {
			still++
		}
	}
}

func rss(pid int) int64 {
	for line := range strings.Lines(read(fmt.Sprintf("/proc/%d/status", pid))) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "VmRSS:" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			return n << 10
		}
	}
	return 0
}

// snapshot says whether it paused the VM, which it leaves paused.
func (h hibernation) snapshot() (bool, error) {
	if !onTime(time.Now(), h.deadline, 0, h.memory, 0) {
		return false, errOutOfTime
	}
	t0 := time.Now()
	if err := put(h.api, "vm.pause", ""); err != nil {
		return false, err
	}
	err := h.pausedSnapshot(t0)
	return true, err
}

func (h hibernation) pausedSnapshot(t0 time.Time) error {
	src, part := filepath.Join(h.scratch, "snap"), snapDir(h.dir)+".part"
	for _, d := range []string{src, part} {
		_ = os.RemoveAll(d)
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("snapshot dir: %w", err)
		}
	}
	if err := put(h.api, "vm.snapshot", `{"destination_url":"file://`+src+`"}`); err != nil {
		return err
	}
	t1 := time.Now()
	in, out, err := pack(src, part, h.deadline)
	if err != nil {
		return err
	}
	meta, _ := json.Marshal(h.meta)
	if err := writeSynced(filepath.Join(part, "meta.json"), meta); err != nil {
		return err
	}
	if err := syncDir(part); err != nil {
		return err
	}
	if err := os.Rename(part, snapDir(h.dir)); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	if err := syncDir(h.dir); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(h.log, "moor-vmhost: hibernated, snapshot %s, pack %s, %d MiB to %d MiB\n", t1.Sub(t0).Round(time.Millisecond),
		time.Since(t1).Round(time.Millisecond), in>>20, out>>20)
	return nil
}

// onTime says a copy that moved done of total bytes in spent ends by deadline: at its own pace after five seconds, at
// priorRate before.
func onTime(now, deadline time.Time, done, total int64, spent time.Duration) bool {
	rate := float64(priorRate)
	if spent >= 5*time.Second && done > 0 {
		rate = float64(done) / spent.Seconds()
	}
	return !now.Add(time.Duration(float64(total-done) / rate * float64(time.Second))).After(deadline)
}

type counter struct {
	r io.Reader
	n *atomic.Int64
}

func (c counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err //nolint:wrapcheck // a reader hands io.EOF on as it is
}

// pack compresses each file of src into part, fsynced, and gives up with errOutOfTime once it would not end by deadline.
func pack(src, part string, deadline time.Time) (int64, int64, error) {
	ents, err := os.ReadDir(src)
	if err != nil {
		return 0, 0, fmt.Errorf("snapshot: %w", err)
	}
	var total, out int64
	for _, e := range ents {
		if st, err := e.Info(); err == nil {
			total += st.Size()
		}
	}
	done := &atomic.Int64{}
	start := time.Now()
	for _, e := range ents {
		n, err := packFile(filepath.Join(src, e.Name()), filepath.Join(part, e.Name()+".zst"), func() bool {
			return onTime(time.Now(), deadline, done.Load(), total, time.Since(start))
		}, done)
		if err != nil {
			return 0, 0, fmt.Errorf("%w, packed %d of %d MiB in %s", err, done.Load()>>20, total>>20, time.Since(start).Round(time.Millisecond))
		}
		out += n
	}
	return total, out, nil
}

func packFile(src, dst string, ok func() bool, done *atomic.Int64) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, fmt.Errorf("pack: %w", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		return 0, fmt.Errorf("pack: %w", err)
	}
	defer func() { _ = out.Close() }()
	cmd := exec.Command("zstd", "-q", "-1", "-T0", "-c")
	cmd.Stdin, cmd.Stdout = counter{in, done}, out
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("zstd: %w", err)
	}
	if err := watch(cmd, ok); err != nil {
		return 0, fmt.Errorf("zstd %s: %w", filepath.Base(src), err)
	}
	if err := dropCache(dst); err != nil {
		return 0, fmt.Errorf("pack: %w", err)
	}
	st, err := out.Stat()
	if err != nil {
		return 0, fmt.Errorf("pack: %w", err)
	}
	return st.Size(), nil
}

// watch waits for cmd, killing it with errOutOfTime once ok says it would end too late.
func watch(cmd *exec.Cmd, ok func() bool) error {
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-exited:
			return err
		case <-tick.C:
			if !ok() {
				_ = cmd.Process.Kill()
				<-exited
				return errOutOfTime
			}
		}
	}
}

func writeSynced(path string, b []byte) error {
	f, err := os.Create(path)
	if err == nil {
		_, err = f.Write(b)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err == nil {
		err = f.Sync()
		_ = f.Close()
	}
	if err != nil && !errors.Is(err, syscall.EINVAL) {
		return fmt.Errorf("sync %s: %w", dir, err)
	}
	return nil
}

// dropCache syncs the file and evicts its pages from the page cache, which the pod's memory limit would count.
func dropCache(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("drop cache: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil {
		return fmt.Errorf("drop cache: %w", err)
	}
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	return nil
}

func memBytes(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimRight(s, "MGmg"), 10, 64)
	if err != nil {
		return 0
	}
	if strings.HasSuffix(strings.ToUpper(s), "G") {
		return n << 30
	}
	return n << 20
}
