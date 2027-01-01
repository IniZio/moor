// Command vmhost is the only program of a Box pod: it boots the Box's VM under cloud-hypervisor and carries the pod's
// 127.0.0.1:2375, where the runner's port-forward lands, to the guest's dockerd over hybrid vsock. `moor-vmhost ready`
// is the pod's readiness probe.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const (
	dockerAddr = "127.0.0.1:2375"
	dockerPort = 2375
)

type config struct {
	dir, kernel, image string
	diskSize           int64
	cpus               int
	memory             string
	grace              time.Duration
}

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

func run(args []string, stderr io.Writer) int {
	var err error
	if len(args) > 0 && args[0] == "ready" {
		err = ready(dockerAddr, 2*time.Second)
	} else {
		var cfg config
		if cfg, err = parse(args); err == nil {
			cfg = fit(cfg, "/sys/fs/cgroup")
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
			err = serve(ctx, cfg, stderr)
			stop()
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "moor-vmhost:", err)
		return 1
	}
	return 0
}

func parse(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("moor-vmhost", flag.ContinueOnError)
	fs.StringVar(&cfg.dir, "dir", "/var/lib/moor", "where the VM's disk and sockets live, the pod's volume")
	fs.StringVar(&cfg.kernel, "kernel", "/opt/boxvm/vmlinux", "guest kernel")
	fs.StringVar(&cfg.image, "image", "/opt/boxvm/rootfs.ext4.zst", "compressed guest disk, unpacked to -dir when absent")
	fs.Int64Var(&cfg.diskSize, "disk-size", 0, "bytes the guest disk grows to; 0 fits it to the free space of the -dir volume, less 5%")
	fs.IntVar(&cfg.cpus, "cpus", 0, "guest vCPUs; 0 is the pod's CPU limit, rounded up")
	fs.StringVar(&cfg.memory, "memory", "", "guest memory; empty is the pod's memory limit less the VMM's headroom")
	fs.DurationVar(&cfg.grace, "grace", 25*time.Second, "how long the guest may take to power off after SIGTERM")
	if err := fs.Parse(args); err != nil {
		return cfg, fmt.Errorf("flags: %w", err)
	}
	return cfg, nil
}

// serve runs the VM until it exits or ctx ends, when it asks the guest to power off.
func serve(ctx context.Context, cfg config, log io.Writer) error {
	if err := setupNetwork(); err != nil {
		return err
	}
	disk, err := unpack(cfg.image, cfg.dir, cfg.diskSize)
	if err != nil {
		return err
	}
	api, vsock := filepath.Join(cfg.dir, "ch.sock"), filepath.Join(cfg.dir, "vsock.sock")
	vm, err := startVM(cfg, disk, api, vsock)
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
	select {
	case err := <-done:
		if err == nil {
			err = errors.New("the guest powered off")
		}
		return fmt.Errorf("cloud-hypervisor exited before SIGTERM: %w", err)
	case <-ctx.Done():
	}
	_, _ = fmt.Fprintln(log, "moor-vmhost: stopping, pressing the guest's power button")
	return stop(api, done, cfg.grace, vm.Process.Kill, log)
}
