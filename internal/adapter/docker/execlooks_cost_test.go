package docker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// costShare is a Box's exec directory the way the runner's look meets it: exec 1 runs and is the one watched, and
// ended others have a command, a log and an exit code file each.
func costShare(tb testing.TB, ended int) string {
	tb.Helper()
	files := map[string]string{"1.cmd": "make e2e\n", "1.log": "building\n"}
	for n := 2; n < 2+ended; n++ {
		files[fmt.Sprintf("%d.cmd", n)] = "make lint\n"
		files[fmt.Sprintf("%d.log", n)] = "fine\n"
		files[fmt.Sprintf("%d.rc", n)] = "0\n"
	}
	dir := tb.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	return dir
}

// lookBox is one look at the Box's directory as Docker.LookExecs makes it, less the docker exec round trip: the real
// script, asked for the execs in only, then the real reader of what it prints. PATH puts shims first when a counter is
// given.
func lookBox(tb testing.TB, dir string, path string, only ...int) map[int]ExecLook {
	tb.Helper()
	args := []string{"-c", execLooks, "sh", dir}
	for _, n := range only {
		args = append(args, strconv.Itoa(n))
	}
	cmd := exec.Command("sh", args...)
	if path != "" {
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	out, err := cmd.Output()
	if err != nil {
		tb.Fatalf("the look failed: %v", err)
	}
	return looksOf(string(out))
}

// BenchmarkLookAtABoxWithEndedExecs is the cost of the runner's once-a-second look at a Box that runs one watched exec,
// by how many ended execs the Box holds. Run it with: go test ./internal/adapter/docker -run '^$' -bench LookAtABox
// -count 10. The ns/op at 200 should stay near the one at 1.
func BenchmarkLookAtABoxWithEndedExecs(b *testing.B) {
	for _, ended := range []int{1, 50, 200} {
		b.Run(fmt.Sprintf("ended=%d", ended), func(b *testing.B) {
			dir := costShare(b, ended)
			if got := lookBox(b, dir, "", 1); got[1].State != domain.ExecRunning {
				b.Fatalf("the watched exec reads %+v, want running", got[1])
			}
			for b.Loop() {
				lookBox(b, dir, "", 1)
			}
		})
	}
}

// countingPath is a PATH whose external commands each add a line to the returned log before they run, so a look's
// processes can be counted. Shell builtins are no process and are not counted.
func countingPath(t *testing.T) (path, log string) {
	t.Helper()
	shims := t.TempDir()
	log = filepath.Join(t.TempDir(), "calls")
	for _, name := range []string{"cat", "sed", "cut", "wc", "date", "stat"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf("#!/bin/sh\necho %s >>%q\nexec %s \"$@\"\n", name, log, real)
		if err := os.WriteFile(filepath.Join(shims, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return shims + ":" + os.Getenv("PATH"), log
}

func callsIn(t *testing.T, log string) int {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

// A look at the execs a Box's watcher asks for costs the same however many ended execs the Box holds, and reads only
// those.
func TestALookAtTheWatchedExecsCostsNoMoreForEndedExecsAround(t *testing.T) {
	path, log := countingPath(t)
	var calls []int
	for _, ended := range []int{0, 1, 50, 200} {
		lookBox(t, costShare(t, ended), path, 1)
		calls = append(calls, callsIn(t, log))
		if err := os.Remove(log); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	for i, c := range calls {
		if c != calls[0] {
			t.Fatalf("a look at exec 1 with %d ended execs around ran %d external commands, with none around %d (all counts %v)", []int{0, 1, 50, 200}[i], c, calls[0], calls)
		}
	}
	if got := lookBox(t, costShare(t, 50), "", 1); len(got) != 1 || got[1].State != domain.ExecRunning {
		t.Fatalf("a look at exec 1 gave %+v, want that exec alone, running", got)
	}
}

// A number the Box has no command file for is left out of the look, so the runner looks at it alone, and a look asked
// for nothing in particular still gives every exec.
func TestALookLeavesOutANumberWithNoCommandFileAndGivesAllWhenNoneIsNamed(t *testing.T) {
	dir := costShare(t, 3)
	if got := lookBox(t, dir, "", 1, 9, 3); len(got) != 2 || got[1].State != domain.ExecRunning || got[3].State != domain.ExecEnded {
		t.Fatalf("a look at 1, 9 and 3 gave %+v, want 1 and 3 only", got)
	}
	if got := lookBox(t, dir, ""); len(got) != 4 {
		t.Fatalf("a look at no number in particular gave %+v, want all four", got)
	}
}
