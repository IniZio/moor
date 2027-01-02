package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	statPort   = 2378
	resizePort = 2379
	diskID     = "root"

	growEvery   = 5 * time.Second
	growSlow    = time.Minute
	growPatient = 6
	growLimit   = 10 * time.Minute
	askLimit    = 4 * time.Second
)

// guestDisk is the guest's root filesystem, its size and what a non-root user may still write, and the disk under it.
type guestDisk struct{ size, free, device int64 }

// askGuest reads what moor-init answers on port, until ctx ends or limit passes.
func askGuest(ctx context.Context, vsock string, port int, limit time.Duration) (string, error) {
	by := time.Now().Add(limit)
	g, err := dialVsockBy(vsock, port, by)
	if err != nil {
		return "", err
	}
	defer func() { _ = g.Close() }()
	defer context.AfterFunc(ctx, func() { _ = g.Close() })()
	_ = g.SetDeadline(by)
	b, err := io.ReadAll(io.LimitReader(g, 512))
	if err != nil {
		return "", fmt.Errorf("ask the guest: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func readGuest(ctx context.Context, vsock string) (guestDisk, error) {
	out, err := askGuest(ctx, vsock, statPort, askLimit)
	if err != nil {
		return guestDisk{}, err
	}
	var block, blocks, avail, sectors int64
	if _, err := fmt.Sscanf(out, "%d/%d/%d\n%d", &block, &blocks, &avail, &sectors); err != nil || block*blocks <= 0 || sectors <= 0 {
		return guestDisk{}, fmt.Errorf("the guest told no disk: %q", out)
	}
	return guestDisk{size: block * blocks, free: block * avail, device: sectors * 512}, nil
}

func volumeSize(dir string) (int64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return 0, fmt.Errorf("statfs: %w", err)
	}
	return int64(fs.Blocks) * int64(fs.Bsize), nil
}

// tellDisk prints the running guest's disk and the claim's, for the runner. It only reads.
func tellDisk(vsock, dir string, out io.Writer) error {
	g, err := readGuest(context.Background(), vsock)
	if err != nil {
		return err
	}
	volume, err := volumeSize(dir)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(struct {
		Size   int64 `json:"size"`
		Free   int64 `json:"free"`
		Volume int64 `json:"volume"`
	}{g.size, g.free, volume})
	if _, err := fmt.Fprintln(out, string(b)); err != nil {
		return fmt.Errorf("tell the disk: %w", err)
	}
	return nil
}

// grower gives the running guest the room its claim gained.
type grower struct {
	api, vsock, dir, disk string
	size                  int64 // -disk-size
	log                   io.Writer
}

// start runs the loop until ctx ends; the channel closes once no pass is under way.
func (g grower) start(ctx context.Context) <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		g.loop(ctx, growEvery, growSlow)
	}()
	return ended
}

// loop grows once at the start, which finishes what a stop or a restore cut short, and then whenever the claim is
// larger. It says a failure that lasts once.
func (g grower) loop(ctx context.Context, every, slow time.Duration) {
	var grown int64
	failed := 0
	for next := every; ; {
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
		var err error
		if grown, err = g.pass(ctx, grown); err == nil {
			failed, next = 0, every
			continue
		}
		if failed++; failed == growPatient && ctx.Err() == nil {
			_, _ = fmt.Fprintln(g.log, "moor-vmhost: grow the guest's disk, still trying:", err)
			next = slow
		}
	}
}

// pass grows the guest if the claim is larger than grown, and returns the claim's size once the guest has it.
func (g grower) pass(ctx context.Context, grown int64) (int64, error) {
	volume, err := volumeSize(g.dir)
	if err != nil || volume <= grown {
		return grown, err
	}
	if err := g.grow(ctx); err != nil {
		return grown, err
	}
	return volume, nil
}

// grow takes the disk file, then cloud-hypervisor's view of it, then the guest's filesystem to the claim's room. Each
// step finds its work done if an earlier pass did it. The guest must answer first, as its disk driver is up from then on.
func (g grower) grow(ctx context.Context) error {
	release, err := lockClaim(ctx, g.dir)
	if err != nil {
		return err
	}
	defer release()
	start := time.Now()
	was, err := readGuest(ctx, g.vsock)
	if err != nil {
		return err
	}
	size, err := g.growFile()
	if err != nil {
		return err
	}
	if was.device < size {
		if err := g.growDevice(ctx, size); err != nil {
			return err
		}
	}
	out, err := askGuest(ctx, g.vsock, resizePort, growLimit)
	if err != nil {
		return err
	}
	if out != "resized" {
		return fmt.Errorf("resize2fs: %q", out)
	}
	now, err := readGuest(ctx, g.vsock)
	if err != nil {
		return err
	}
	if now.size > was.size {
		_, _ = fmt.Fprintf(g.log, "moor-vmhost: guest disk grew from %d to %d MiB in %s\n", was.size>>20, now.size>>20, time.Since(start).Round(time.Millisecond))
	}
	return g.reached(now.size, size)
}

// reached fails unless the guest's filesystem fills its disk of size bytes, less ext4's tables, and that disk the room
// the claim has now. growFile reads too little room if the guest punches holes meanwhile, as a trim a restore resumed does.
func (g grower) reached(guest, size int64) error {
	want := g.size
	if want == 0 {
		room, err := volumeRoom(g.dir, g.disk)
		if err != nil {
			return err
		}
		want = diskTarget(room, size)
	}
	if size < want/100*99 || guest < size/100*90 {
		return fmt.Errorf("the guest has %d MiB of a %d MiB disk, and the claim has room for %d MiB", guest>>20, size>>20, want>>20)
	}
	return nil
}

func (g grower) growFile() (int64, error) {
	room, err := volumeRoom(g.dir, g.disk)
	if err != nil {
		return 0, err
	}
	if err := growDisk(g.disk, g.size, room); err != nil {
		return 0, err
	}
	st, err := os.Stat(g.disk)
	if err != nil {
		return 0, fmt.Errorf("disk: %w", err)
	}
	return st.Size(), nil
}

// growDevice gives the VM's disk size bytes, which must be the file's size, as cloud-hypervisor cuts the file to it.
func (g grower) growDevice(ctx context.Context, size int64) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("stopping: %w", err)
	}
	if err := put(g.api, "vm.resize-disk", fmt.Sprintf(`{"id":%q,"desired_size":%d}`, diskID, size)); err != nil {
		return err
	}
	return g.seen(ctx, size)
}

// seen waits for the guest's kernel to take the disk's new size, without which resize2fs finds nothing to do.
func (g grower) seen(ctx context.Context, size int64) error {
	for range 50 {
		now, err := readGuest(ctx, g.vsock)
		if err != nil {
			return err
		}
		if now.device >= size {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the guest does not see its disk's new size")
}
