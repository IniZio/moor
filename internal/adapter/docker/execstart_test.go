package docker

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	tokenA = "0123456789abcdef0123456789abcdef"
	tokenB = "fedcba9876543210fedcba9876543210"
)

// execShare is an empty exec directory in which execStart runs as in a Box, with no session file.
func execShare(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE"} {
		t.Setenv(name, "")
	}
	return t.TempDir()
}

func startIn(t *testing.T, dir, command, token string) string {
	t.Helper()
	return strings.TrimSpace(runShell(t, execStart, dir, command, "", token))
}

// ended waits until exec num of dir ended.
func ended(t *testing.T, dir, num string) {
	t.Helper()
	for range 1000 {
		if _, err := os.Stat(filepath.Join(dir, num+".rc")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("exec %s did not end", num)
}

func linesOf(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func TestAStartWithATokenTheBoxHasGivesItsNumberAndRunsNothing(t *testing.T) {
	dir := execShare(t)
	ran := filepath.Join(t.TempDir(), "ran")
	command := "echo ran >>" + ran
	for i, c := range []struct{ token, want string }{{tokenA, "1"}, {tokenA, "1"}, {tokenB, "2"}, {"", "3"}, {"", "4"}, {tokenA, "1"}} {
		got := startIn(t, dir, command, c.token)
		if got != c.want {
			t.Fatalf("start %d with token %q gave exec %q, want %s", i, c.token, got, c.want)
		}
		ended(t, dir, got)
	}
	if n := linesOf(t, ran); n != 4 {
		t.Errorf("the command ran %d times, want once for each of 4 starts", n)
	}
}

func TestStartsAtOnceWithOneTokenRunTheCommandOnce(t *testing.T) {
	dir := execShare(t)
	ran := filepath.Join(t.TempDir(), "ran")
	got := make([]string, 20)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { got[i] = startIn(t, dir, "echo ran >>"+ran, tokenA) })
	}
	wg.Wait()
	for _, n := range got {
		if n != "1" {
			t.Fatalf("starts at once gave execs %q, want exec 1 alone", got)
		}
	}
	ended(t, dir, "1")
	if n := linesOf(t, ran); n != 1 {
		t.Errorf("the command ran %d times, want once", n)
	}
	if cmds, _ := filepath.Glob(filepath.Join(dir, "*.cmd")); len(cmds) != 1 {
		t.Errorf("command files %q, want one", cmds)
	}
}

// The command must not inherit the start's lock, which would hold back every later start until it ended.
func TestACommandThatRunsHoldsBackNoOtherStart(t *testing.T) {
	dir := execShare(t)
	slow := startIn(t, dir, "sleep 5", tokenA)
	startIn(t, dir, "true", tokenB)
	if _, err := os.Stat(filepath.Join(dir, slow+".rc")); err == nil {
		t.Error("the second start answered only once the first command ended")
	}
	ended(t, dir, slow)
}
