package main

import (
	"os"
	"path/filepath"
	"testing"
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
	// A pod of -pod-memory 6Gi and -pod-cpu 1500m.
	got := fit(config{}, cgroup(t, "6442450944", "150000 100000"))
	if got.memory != "5888M" || got.cpus != 2 {
		t.Errorf("memory %q cpus %d, want 5888M and 2", got.memory, got.cpus)
	}
}

func TestAPodWithoutLimitsGetsTheFallbackGuest(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{cgroup(t, "max", "max 100000"), cgroup(t, "", "")} {
		if got := fit(config{}, dir); got.memory != fallbackMemory || got.cpus != fallbackCPUs {
			t.Errorf("memory %q cpus %d, want the fallbacks", got.memory, got.cpus)
		}
	}
}

func TestFlagsOutrankThePodLimits(t *testing.T) {
	t.Parallel()
	if got := fit(config{memory: "1024M", cpus: 1}, cgroup(t, "6442450944", "400000 100000")); got.memory != "1024M" || got.cpus != 1 {
		t.Errorf("memory %q cpus %d, want the flags' 1024M and 1", got.memory, got.cpus)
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
