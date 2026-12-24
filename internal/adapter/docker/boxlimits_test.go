package docker

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// userServiceOOM is what systemd gives a user service such as the runner, which cannot lower it without root.
const userServiceOOM = 200

func TestABoxThatEatsItsMemoryLosesItsOwnProcessAndNothingElse(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "eater", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	if err := d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	box := d.name(key.Task, string(Box))
	keepWhatEndedTheBox(t, box)
	limitedToHalf(t, box)

	before := ids(t, d)
	sh(t, "docker", "update", "--memory", "1g", "--memory-swap", "1g", "--cpus", "1", box)
	if out, err := inBox(d, key.Task, "docker pull -q "+nestedImage+" && docker run -d --name idle --entrypoint sleep "+nestedImage+" 600"); err != nil {
		t.Fatalf("start a nested container: %v: %s", err, out)
	}
	everyProcessGoesBeforeTheRunner(t, box)

	logMemoryEvents(t, box)
	n, err := d.StartExec(ctx, key.Task, domain.MainBox, "", "docker run --rm --entrypoint tail "+nestedImage+" /dev/zero")
	if err != nil {
		t.Fatal(err)
	}
	if look := execEnd(t, d, key.Task, n); look.Code != 137 {
		t.Errorf("the exec that ate the Box's memory ended %+v, want code 137", look)
	}
	if after := ids(t, d); !equal(before, after) {
		t.Errorf("the task's containers changed: %v then %v", before, after)
	}
	if out, err := inBox(d, key.Task, "docker version -f '{{.Server.Version}}'"); err != nil {
		t.Errorf("the Box's Docker after the kill: %v: %s", err, out)
	}
}

// logged runs docker and returns what it printed, with any error as text, so a failed read is logged and never fails a test.
func logged(args ...string) string {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Sprintf("%s(docker %s: %v)", out, strings.Join(args, " "), err)
	}
	return string(out)
}

func logMemoryEvents(t *testing.T, box string) {
	t.Helper()
	t.Logf("the Box's memory counters before the exec eats its memory:\n%s", logged("exec", "-u", "0", box, "sh", "-c",
		`cd /sys/fs/cgroup && for f in memory.events memory.oom.group; do echo "== $f"; cat $f 2>&1; done`))
}

// keepWhatEndedTheBox registers a cleanup that runs before the one that takes the Box down, and logs how the Box ended when the test failed.
func keepWhatEndedTheBox(t *testing.T, box string) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		t.Logf("the Box's state: %s", logged("inspect", "-f",
			"status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}} error={{.State.Error}} finished={{.State.FinishedAt}}", box))
		t.Logf("the last 80 lines of the Box's log:\n%s", logged("logs", "--tail", "80", box))
	})
}

// limitedToHalf fails the test unless the Box may use half the machine's memory, and no swap beyond it.
func limitedToHalf(t *testing.T, box string) {
	t.Helper()
	total, err := strconv.ParseInt(sh(t, "docker", "info", "--format", "{{.MemTotal}}"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%d %d", total/2, total/2)
	if got := sh(t, "docker", "inspect", "-f", "{{.HostConfig.Memory}} {{.HostConfig.MemorySwap}}", box); got != want {
		t.Errorf("the Box's memory, and memory with swap, are %q, want %q", got, want)
	}
}

func everyProcessGoesBeforeTheRunner(t *testing.T, box string) {
	t.Helper()
	out, err := exec.Command("docker", "exec", "-u", "0", box, "sh", "-c",
		`for p in /proc/[0-9]*; do a=$(cat $p/oom_score_adj 2>/dev/null) && echo "$a $(cat $p/comm 2>/dev/null)"; done`).CombinedOutput()
	if err != nil {
		t.Fatalf("read the Box's scores: %v: %s", err, out)
	}
	seen := string(out)
	for l := range strings.Lines(seen) {
		adj, comm, _ := strings.Cut(strings.TrimSpace(l), " ")
		if n, err := strconv.Atoi(adj); err != nil || n <= userServiceOOM {
			t.Errorf("%s in the Box has the adjustment %q, want more than the runner's %d", comm, adj, userServiceOOM)
		}
	}
	for _, comm := range []string{"dockerd", "containerd-shim", "sleep"} {
		if !strings.Contains(seen, " "+comm+"\n") {
			t.Errorf("the Box runs no %s, so its score was not read:\n%s", comm, seen)
		}
	}
	t.Logf("oom_score_adj in the Box:\n%s", seen)
}
