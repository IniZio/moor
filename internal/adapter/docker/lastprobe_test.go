package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// failingProbes puts a docker on the PATH that fails every exec and logs each call's arguments, one line per call, to the
// file it returns.
func failingProbes(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$1\" in\nexec) echo 'not ready' >&2; exit 1;;\nlogs) echo 'a log line';;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// probesOf are the exec calls the fake docker logged, in order.
func probesOf(t *testing.T, log string) []string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var probes []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, "exec ") {
			probes = append(probes, l)
		}
	}
	return probes
}

func newWaiter(t *testing.T) *Docker {
	t.Helper()
	d, err := New(Config{Prefix: "moorft-wait"})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A wait that runs out of time asks its last probe to explain itself and no probe before it: the explanation costs
// processes in a part that may be short of CPU for the very reason it is not ready.
func TestOnlyTheLastProbeOfAWaitThatRanOutOfTimeAsksToExplain(t *testing.T) {
	log := failingProbes(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := newWaiter(t).waitPart(ctx, "moorft-wait-t-box", []string{"check"})
	if err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("waitPart returned %v, want the not-ready error", err)
	}
	probes := probesOf(t, log)
	if len(probes) < 3 {
		t.Fatalf("%d probes in a second, want at least 3: %q", len(probes), probes)
	}
	for i, p := range probes {
		if asked := strings.Contains(p, "BOX_READY_WHY=1"); asked != (i == len(probes)-1) {
			t.Errorf("probe %d of %d is %q: asked to explain is %v, want it true for the last probe alone", i+1, len(probes), p, asked)
		}
	}
}

// A person who stops the task while the Box starts waits for nothing: the wait returns with no probe after the cancel.
func TestACancelledWaitRunsNoMoreProbes(t *testing.T) {
	log := failingProbes(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if err := newWaiter(t).waitPart(ctx, "moorft-wait-t-box", []string{"check"}); err == nil {
		t.Fatal("waitPart returned nil, want the not-ready error")
	}
	if probes := probesOf(t, log); len(probes) != 1 {
		t.Errorf("%d probes ran, want the one before the cancel: %q", len(probes), probes)
	}
}
