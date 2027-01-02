// Command vmhost is the only program of a Box pod: it boots the Box's VM under cloud-hypervisor and carries the pod's
// 127.0.0.1:2375, where the runner's port-forward lands, to the guest's dockerd over hybrid vsock. `moor-vmhost ready`
// is the pod's readiness probe, `moor-vmhost trim` trims the running Box at once and `moor-vmhost disk` tells its disk.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/adapter/kube"
)

const (
	dockerAddr = "127.0.0.1:2375"
	dockerPort = 2375
	volume     = "/var/lib/moor"
)

type config struct {
	dir, kernel, image string
	diskSize           int64
	cpus               int
	memory             string
	grace, hibernateBy time.Duration
	scratch            string
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	vsock := filepath.Join(volume, "vsock.sock")
	var err error
	switch {
	case len(args) == 0 || strings.HasPrefix(args[0], "-"):
		err = start(args, stderr)
	case args[0] == "ready":
		err = ready(dockerAddr, 2*time.Second)
	case args[0] == "trim":
		err = errors.Join(trim(context.Background(), vsock, volume, stderr))
	case args[0] == "disk":
		err = tellDisk(vsock, volume, stdout)
	default:
		err = fmt.Errorf("unknown command %q: want ready, trim, disk, or flags to run the VM", args[0])
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "moor-vmhost:", err)
		return 1
	}
	return 0
}

func start(args []string, stderr io.Writer) error {
	cfg, err := parse(args)
	if err != nil {
		return err
	}
	cfg = fit(cfg, "/sys/fs/cgroup")
	limit, guest := read("/sys/fs/cgroup/memory.max"), memBytes(cfg.memory)
	if err := podRoom(limit, guest); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stderr, "moor-vmhost: pod limit %q, guest %d, needs %d\n", limit, guest, kube.VMLimit(guest))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return serve(ctx, cfg, stderr)
}

func parse(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("moor-vmhost", flag.ContinueOnError)
	fs.StringVar(&cfg.dir, "dir", volume, "where the VM's disk and sockets live, the pod's volume")
	fs.StringVar(&cfg.kernel, "kernel", "/opt/boxvm/vmlinux", "guest kernel")
	fs.StringVar(&cfg.image, "image", "/opt/boxvm/rootfs.ext4.zst", "compressed guest disk, unpacked to -dir when absent")
	fs.Int64Var(&cfg.diskSize, "disk-size", 0, "bytes the guest disk grows to; 0 fits it to the free space of the -dir volume, less 5%")
	fs.IntVar(&cfg.cpus, "cpus", 0, "guest vCPUs; 0 is the pod's CPU limit, rounded up")
	fs.StringVar(&cfg.memory, "memory", "", "guest memory, required, such as 4096M or 4G; the pod's memory limit must hold it plus its page tables and the VMM")
	fs.DurationVar(&cfg.grace, "grace", 25*time.Second, "how long the guest may take to power off after SIGTERM")
	fs.DurationVar(&cfg.hibernateBy, "hibernate-by", 270*time.Second, "how long after SIGTERM the snapshot must be on -dir, else the guest powers off")
	fs.StringVar(&cfg.scratch, "scratch", "/var/lib/moor-scratch", "node-local room for the snapshot before it is packed onto -dir")
	if err := fs.Parse(args); err != nil {
		return cfg, fmt.Errorf("flags: %w", err)
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unknown argument %q", fs.Arg(0))
	}
	if cfg.memory == "" {
		return cfg, errors.New("no guest size given")
	}
	return cfg, nil
}

// serve runs the VM until it exits or ctx ends, when it asks the guest to power off.
func serve(ctx context.Context, cfg config, log io.Writer) error {
	if err := setupNetwork(); err != nil {
		return err
	}
	_, err := os.Stat(filepath.Join(cfg.dir, "rootfs.ext4"))
	fresh := errors.Is(err, os.ErrNotExist)
	disk, err := unpack(cfg.image, cfg.dir, cfg.diskSize)
	if err != nil {
		return err
	}
	api, vsock := sockets(cfg)
	meta := currentMeta(cfg)
	vm, restored, err := boot(cfg, fresh, disk, meta, log)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- vm.Wait() }()
	ln, err := listen(dockerAddr)
	if err != nil {
		_ = vm.Process.Kill()
		<-done
		return err
	}
	defer func() { _ = ln.Close() }()
	go relay(ln, vsock, dockerPort, log)
	if restored {
		afterRestore(api, vsock, log)
	}
	go trimLoop(ctx, vsock, cfg.dir, trimFirst, trimEvery, log)
	growing := grower{api: api, vsock: vsock, dir: cfg.dir, disk: disk, size: cfg.diskSize, log: log}.start(ctx)
	select {
	case err := <-done:
		if err == nil {
			err = errors.New("the guest powered off")
		}
		return fmt.Errorf("cloud-hypervisor exited before SIGTERM: %w", err)
	case <-ctx.Done():
	}
	deadline := time.Now().Add(hibernateBy(cfg))
	<-growing // a resize would set the paused VM's disk going again
	h := hibernation{
		dir: cfg.dir, scratch: cfg.scratch, api: api, pid: vm.Process.Pid, memory: memBytes(cfg.memory), meta: meta,
		deadline: deadline, log: log,
	}
	if h.hibernate() == nil {
		_ = vm.Process.Kill()
		<-done
		return nil
	}
	_, _ = fmt.Fprintln(log, "moor-vmhost: stopping, pressing the guest's power button")
	return stop(api, done, cfg.grace, vm.Process.Kill, log)
}

// boot restores the volume's snapshot when it fits this build, and otherwise boots the guest afresh. A start that is not
// the volume's first says in wake.json which it did and why.
func boot(cfg config, fresh bool, disk string, meta snapMeta, log io.Writer) (*exec.Cmd, bool, error) {
	api, vsock := sockets(cfg)
	ok, why := chooseStart(cfg.dir, meta)
	if ok {
		vm, err := restore(cfg.dir, cfg.scratch, api, func(src string) (*exec.Cmd, error) { return restoreVM(api, vsock, src) }, log)
		if err == nil {
			return vm, true, writeWake(cfg.dir, wake{Restored: true})
		}
		_ = os.RemoveAll(snapDir(cfg.dir))
		why = reasonFailed + ": " + err.Error()
	}
	_ = os.Remove(filepath.Join(cfg.dir, "wake.json"))
	if !fresh {
		_, _ = fmt.Fprintln(log, "moor-vmhost: cold boot:", why)
		if err := writeWake(cfg.dir, wake{Reason: why}); err != nil {
			return nil, false, err
		}
	}
	vm, err := startVM(cfg, disk, api, vsock)
	return vm, false, err
}

func sockets(cfg config) (api, vsock string) {
	return filepath.Join(cfg.dir, "ch.sock"), filepath.Join(cfg.dir, "vsock.sock")
}

// hibernateBy is -hibernate-by, or once a duration in the volume's hibernate-by file, which tests use to force the fallback.
func hibernateBy(cfg config) time.Duration {
	knob := filepath.Join(cfg.dir, "hibernate-by")
	d, err := time.ParseDuration(read(knob))
	_ = os.Remove(knob)
	if err == nil {
		return d
	}
	return cfg.hibernateBy
}
