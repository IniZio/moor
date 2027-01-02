package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/kube"
)

func cgroup(t *testing.T, memory, cpu string) string {
	t.Helper()
	dir := t.TempDir()
	for name, v := range map[string]string{"memory.max": memory, "cpu.max": cpu} {
		if v == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheGuestFillsThePodLimits(t *testing.T) {
	t.Parallel()
	// A pod of -pod-memory 6Gi and -pod-cpu 1500m: the CPU limit sizes the guest, the memory limit does not.
	got := fit(config{memory: "4096M"}, cgroup(t, "6442450944", "150000 100000"))
	if got.memory != "4096M" || got.cpus != 2 {
		t.Errorf("memory %q cpus %d, want 4096M and 2", got.memory, got.cpus)
	}
}

func TestAPodWithoutLimitsGetsTheFallbackGuest(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{cgroup(t, "max", "max 100000"), cgroup(t, "", "")} {
		if got := fit(config{}, dir); got.cpus != fallbackCPUs {
			t.Errorf("cpus %d, want the fallback", got.cpus)
		}
	}
}

func TestFlagsOutrankThePodLimits(t *testing.T) {
	t.Parallel()
	if got := fit(config{memory: "1024M", cpus: 1}, cgroup(t, "6442450944", "400000 100000")); got.memory != "1024M" || got.cpus != 1 {
		t.Errorf("memory %q cpus %d, want the flags' 1024M and 1", got.memory, got.cpus)
	}
}

func TestPodRoom(t *testing.T) {
	t.Parallel()
	guest := int64(4 << 30)
	for _, c := range []struct {
		name string
		max  string
		ok   bool
	}{
		{"below", strconv.FormatInt(kube.VMLimit(guest)-1, 10), false},
		{"exact", strconv.FormatInt(kube.VMLimit(guest), 10), true},
		{"unlimited", "max", true},
	} {
		if err := podRoom(c.max, guest); (err == nil) != c.ok {
			t.Errorf("%s: podRoom(%q) = %v", c.name, c.max, err)
		}
	}
}

func TestFlagsNeedAGuestSize(t *testing.T) {
	t.Parallel()
	if _, err := parse(nil); err == nil || err.Error() != "no guest size given" {
		t.Errorf("parse without -memory: %v", err)
	}
	if cfg, err := parse([]string{"-memory", "4G"}); err != nil || memBytes(cfg.memory) != 4<<30 {
		t.Errorf("parse -memory 4G: %v %q", err, cfg.memory)
	}
}

func TestVMArgsPrefaultAndDirectIO(t *testing.T) {
	t.Parallel()
	got := strings.Join(vmArgs(config{memory: "4096M", cpus: 2}, "/d/rootfs.ext4", "api", "vs"), " ")
	for _, want := range []string{"size=4096M,prefault=on", "path=/d/rootfs.ext4,image_type=raw,direct=on"} {
		if !strings.Contains(got, want) {
			t.Errorf("args lack %q: %s", want, got)
		}
	}
	if r := strings.Join(restoreArgs("api", "/s"), " "); !strings.Contains(r, "source_url=file:///s,prefault=on") {
		t.Errorf("restore args lack prefault: %s", r)
	}
}

func TestTheGuestResolvesThePodsSearchDomains(t *testing.T) {
	t.Parallel()
	pod := "search moor-boxes.svc.cluster.local svc.cluster.local cluster.local\nnameserver 10.43.0.10\nnameserver 10.43.0.11\noptions ndots:5\n"
	if got, want := dnsArgs(pod), "moor.dns=10.43.0.10 moor.search=moor-boxes.svc.cluster.local,svc.cluster.local,cluster.local"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := dnsArgs(""); got != "moor.dns=1.1.1.1" {
		t.Errorf("no resolv.conf: got %q", got)
	}
}
