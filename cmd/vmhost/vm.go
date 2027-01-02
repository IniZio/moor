package main

import (
	"bytes"
	"context"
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
	"syscall"
	"time"
)

const (
	tap      = "tap0"
	tapCIDR  = "192.168.249.1/24"
	guestNet = "192.168.249.0/24"
)

func sh(args ...string) error {
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

// setupNetwork gives the guest tap0 and masquerades its traffic out of the pod. A restarted container finds both done.
func setupNetwork() error {
	if _, err := os.Stat("/sys/class/net/" + tap); err != nil {
		if err := sh("ip", "tuntap", "add", "dev", tap, "mode", "tap"); err != nil {
			return err
		}
		if err := sh("ip", "addr", "add", tapCIDR, "dev", tap); err != nil {
			return err
		}
	}
	if err := sh("ip", "link", "set", tap, "up"); err != nil {
		return err
	}
	if b, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); strings.TrimSpace(string(b)) != "1" {
		if err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644); err != nil {
			return fmt.Errorf("ip_forward: %w", err)
		}
	}
	rule := []string{"POSTROUTING", "-s", guestNet, "!", "-o", tap, "-j", "MASQUERADE"}
	if sh(append([]string{"iptables", "-t", "nat", "-C"}, rule...)...) == nil {
		return nil
	}
	return sh(append([]string{"iptables", "-t", "nat", "-A"}, rule...)...)
}

// diskTarget is the size the guest disk grows to when -disk-size is 0: the volume's free bytes
// less 5% headroom, rounded down to MiB, and never below the existing size.
func diskTarget(free, existing int64) int64 {
	target := free - free/20
	target -= target % (1 << 20)
	return max(target, existing)
}

// volumeRoom is the bytes the disk file may span on dir's volume: what is free plus what the file already holds. The
// sync comes first, so a hole the guest punched is free by then. ext4 counts it free at once.
func volumeRoom(dir, disk string) (int64, error) {
	if err := syncVolume(dir); err != nil {
		return 0, err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return 0, fmt.Errorf("statfs: %w", err)
	}
	room := int64(fs.Bavail) * int64(fs.Bsize)
	if st, err := os.Stat(disk); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			room += sys.Blocks * 512
		}
	}
	return room, nil
}

// unpack writes the guest disk to dir once, sparse, and grows the file to size (0 fits the volume); the guest grows its filesystem.
func unpack(image, dir string, size int64) (string, error) {
	disk := filepath.Join(dir, "rootfs.ext4")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("disk dir: %w", err)
	}
	room, err := volumeRoom(dir, disk)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(disk); errors.Is(err, os.ErrNotExist) {
		if err := sh("zstd", "-dqf", "--sparse", image, "-o", disk+".part"); err != nil {
			return "", err
		}
		if err := os.Rename(disk+".part", disk); err != nil {
			return "", fmt.Errorf("disk: %w", err)
		}
	}
	return disk, growDisk(disk, size, room)
}

// growDisk extends disk to size, or to what room allows when size is 0; it never shrinks.
func growDisk(disk string, size, room int64) error {
	st, err := os.Stat(disk)
	if err != nil {
		return fmt.Errorf("disk: %w", err)
	}
	if size == 0 {
		size = diskTarget(room, st.Size())
	}
	size -= size % 4096 // direct=on refuses a resize to an unaligned size
	if st.Size() < size {
		if err := os.Truncate(disk, size); err != nil {
			return fmt.Errorf("grow disk: %w", err)
		}
	}
	return nil
}

// dnsArgs is the guest's kernel command line for the pod's resolv.conf: its first nameserver, and its search domains,
// so the guest resolves the short cluster names the pod does, such as the portal's service.
func dnsArgs(resolv string) string {
	ns, search := "1.1.1.1", ""
	seen := false
	for line := range strings.Lines(resolv) {
		f := strings.Fields(line)
		switch {
		case len(f) > 1 && f[0] == "nameserver" && !seen:
			ns, seen = f[1], true
		case len(f) > 1 && f[0] == "search":
			search = strings.Join(f[1:], ",")
		}
	}
	if search == "" {
		return "moor.dns=" + ns
	}
	return "moor.dns=" + ns + " moor.search=" + search
}

func removeSockets(socks ...string) error {
	for _, s := range socks {
		if err := os.Remove(s); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stale socket: %w", err)
		}
	}
	return nil
}

func startVM(cfg config, disk, api, vsock string) (*exec.Cmd, error) {
	if err := removeSockets(api, vsock); err != nil {
		return nil, err
	}
	return launch(vmArgs(cfg, disk, api, vsock)...)
}

// vmArgs is the cloud-hypervisor command line of a fresh guest. The guest's RAM is prefaulted and its disk opened with
// O_DIRECT, so the pod's memory is the guest's from the start and the host page cache holds none of the disk.
func vmArgs(cfg config, disk, api, vsock string) []string {
	return []string{
		"cloud-hypervisor",
		"--api-socket", "path=" + api,
		"--kernel", cfg.kernel,
		"--cmdline", "console=ttyS0 quiet root=/dev/vda rw init=/sbin/moor-init " + dnsArgs(read("/etc/resolv.conf")),
		"--disk", "id=" + diskID + ",path=" + disk + ",image_type=raw,direct=on",
		"--cpus", "boot=" + strconv.Itoa(cfg.cpus),
		"--memory", "size=" + cfg.memory + ",prefault=on",
		"--net", "tap=" + tap + ",mac=52:54:00:12:34:56",
		"--vsock", "cid=3,socket=" + vsock,
		"--balloon", "size=0,deflate_on_oom=on,free_page_reporting=on",
		"--serial", "tty", "--console", "off",
	}
}

// restoreVM starts cloud-hypervisor from the snapshot in src, paused; the snapshot names the disk, tap and sockets.
func restoreVM(api, vsock, src string) (*exec.Cmd, error) {
	if err := removeSockets(api, vsock); err != nil {
		return nil, err
	}
	return launch(restoreArgs(api, src)...)
}

// restoreArgs prefaults on restore too: cloud-hypervisor does not take it from the snapshot.
func restoreArgs(api, src string) []string {
	return []string{"cloud-hypervisor", "--api-socket", "path=" + api, "--restore", "source_url=file://" + src + ",prefault=on"}
}

func launch(args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cloud-hypervisor: %w", err)
	}
	return cmd, nil
}

func powerButton(api string) error {
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", api)
		},
	}}
	req, err := http.NewRequest(http.MethodPut, "http://localhost/api/v1/vm.power-button", http.NoBody)
	if err != nil {
		return fmt.Errorf("power button: %w", err)
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("power button: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("power button: %s: %s", resp.Status, bytes.TrimSpace(b))
	}
	return nil
}

// stop presses the guest's power button and waits up to grace for the VM to exit, then kills it.
func stop(api string, done <-chan error, grace time.Duration, kill func() error, log io.Writer) error {
	if err := powerButton(api); err != nil {
		_, _ = fmt.Fprintln(log, "moor-vmhost:", err)
	}
	start := time.Now()
	select {
	case <-done:
		_, _ = fmt.Fprintf(log, "moor-vmhost: guest powered off in %s\n", time.Since(start).Round(time.Millisecond))
		return nil
	case <-time.After(grace):
	}
	_ = kill()
	<-done
	return fmt.Errorf("guest did not power off in %s, killed", grace)
}
