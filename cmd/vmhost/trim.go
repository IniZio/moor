package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	trimPort  = 2377
	trimFirst = 5 * time.Minute
	trimEvery = time.Hour
	trimLimit = 30 * time.Minute
	fitrim    = 0xc0185879
)

// trimLoop gives space freed in the Box back to the cluster's storage, soon after a start and then every hour, so a Box
// that sleeps often trims too. It says each layer's failure once and carries on.
func trimLoop(ctx context.Context, vsock, dir string, first, every time.Duration, log io.Writer) {
	next := time.NewTimer(first)
	defer next.Stop()
	said := map[string]bool{}
	sayOnce := func(layer string, err error) {
		if err != nil && ctx.Err() == nil && !said[layer] {
			said[layer] = true
			_, _ = fmt.Fprintf(log, "moor-vmhost: trim the %s, said once: %v\n", layer, err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		}
		guest, claim := trim(ctx, vsock, dir, log)
		sayOnce("guest", guest)
		sayOnce("claim", claim)
		next.Reset(every)
	}
}

// trim is one pass: the guest first, whose discards punch holes in rootfs.ext4, then the claim, which then has them free.
// No grow runs beside it.
func trim(ctx context.Context, vsock, dir string, log io.Writer) (guest, claim error) {
	release, err := lockClaim(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer release()
	guest = trimGuest(vsock)
	if err := ctx.Err(); err != nil {
		return guest, fmt.Errorf("stopping: %w", err)
	}
	return guest, trimClaim(dir, log)
}

// lockClaim waits until no trim or grow holds dir, in this process or another, or until ctx ends.
func lockClaim(ctx context.Context, dir string) (release func(), err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("lock the claim: %w", err)
	}
	for ctx.Err() == nil {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("lock the claim: %w", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = f.Close()
	return nil, fmt.Errorf("lock the claim: %w", ctx.Err())
}

func syncVolume(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sync the volume: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := unix.Syncfs(int(f.Fd())); err != nil {
		return fmt.Errorf("sync the volume: %w", err)
	}
	return nil
}

// trimGuest has moor-init run fstrim on the guest's root and waits for its answer.
func trimGuest(vsock string) error {
	g, err := dialVsock(vsock, trimPort)
	if err != nil {
		return err
	}
	defer func() { _ = g.Close() }()
	_ = g.SetDeadline(time.Now().Add(trimLimit))
	b, err := io.ReadAll(io.LimitReader(g, 512))
	if err != nil {
		return fmt.Errorf("fstrim: %w", err)
	}
	if out := strings.TrimSpace(string(b)); out != "trimmed" {
		return fmt.Errorf("fstrim: %q", out)
	}
	return nil
}

// trimClaim discards the free blocks of dir's filesystem, which needs CAP_SYS_ADMIN. The sync commits the guest's
// punched holes, which are not free before that.
func trimClaim(dir string, log io.Writer) error {
	if err := syncVolume(dir); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("fitrim: %w", err)
	}
	defer func() { _ = f.Close() }()
	r := struct{ start, length, minlen uint64 }{length: ^uint64(0)}
	start := time.Now()
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), fitrim, uintptr(unsafe.Pointer(&r))); errno != 0 {
		return fmt.Errorf("fitrim %s: %w", dir, errno)
	}
	_, _ = fmt.Fprintf(log, "moor-vmhost: trimmed, claim discarded %d MiB in %s\n", r.length>>20, time.Since(start).Round(time.Millisecond))
	return nil
}
