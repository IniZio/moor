package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// shareOf writes an exec directory of files by name, each command file made at made.
func shareOf(t *testing.T, made time.Time, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(name) == ".cmd" {
			if err := os.Chtimes(path, made, made); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func runShell(t *testing.T, script string, args ...string) string {
	t.Helper()
	out, err := exec.Command("sh", append([]string{"-c", script, "sh"}, args...)...).Output()
	if err != nil {
		t.Fatalf("the script failed: %v, printed %q", err, out)
	}
	return string(out)
}

func lookIn(t *testing.T, dir string, num string) ExecLook {
	t.Helper()
	out := runShell(t, execLook, filepath.Join(dir, num))
	look, ok := lookOf(out)
	if !ok {
		t.Fatalf("the look printed %q", out)
	}
	return look
}

// A start cut before its wrapper wrote the group file leaves a command file alone: no process of it can exist once the
// start's grace passed, so it reads gone then, and running before.
func TestAStartCutBeforeItsGroupReadsGoneOnceItsGracePassed(t *testing.T) {
	fresh := shareOf(t, time.Now(), map[string]string{"1.cmd": "make e2e\n", "1.log": ""})
	if got := lookIn(t, fresh, "1"); got.State != domain.ExecRunning {
		t.Fatalf("a start just made reads %+v, want running", got)
	}
	old := shareOf(t, time.Now().Add(-2*execStartGrace), map[string]string{"1.cmd": "make e2e\n"})
	if got := lookIn(t, old, "1"); got.State != domain.ExecGone {
		t.Fatalf("a start cut %v ago reads %+v, want gone", 2*execStartGrace, got)
	}
}

// An exit code file that holds no code never changes, since its wrapper writes it whole: it reads ended, with a code
// the type marks unknown.
func TestAnRCThatHoldsNoCodeReadsEndedWithTheCodeUnknown(t *testing.T) {
	dir := shareOf(t, time.Now(), map[string]string{"1.cmd": "make e2e\n", "1.log": "ok\n", "1.rc": "garbage\n"})
	if got := lookIn(t, dir, "1"); got.State != domain.ExecEnded || got.Code != domain.ExecCodeUnknown {
		t.Fatalf("a garbage rc reads %+v, want ended with code %d", got, domain.ExecCodeUnknown)
	}
	if got := looksOf(runShell(t, execLooks, dir)); got[1].State != domain.ExecEnded || got[1].Code != domain.ExecCodeUnknown {
		t.Fatalf("the listing reads a garbage rc as %+v", got[1])
	}
}

// One listing gives every exec of a Box, and passes over a file whose name is no exec number.
func TestAListingGivesEveryExecAndSkipsFilesThatAreNoExec(t *testing.T) {
	dir := shareOf(t, time.Now(), map[string]string{
		"notes.cmd": "", "1x.cmd": "", "1.cmd": "make e2e\n", "1.log": "", "2.cmd": "make lint\n", "2.log": "fine\n", "2.rc": "3\n",
	})
	got := looksOf(runShell(t, execLooks, dir))
	want := map[int]ExecLook{1: {State: domain.ExecRunning}, 2: {State: domain.ExecEnded, Code: 3, Bytes: 5}}
	if len(got) != len(want) || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("the listing read %+v, want %+v", got, want)
	}
	if got := looksOf(runShell(t, execLooks, filepath.Join(dir, "none"))); len(got) != 0 {
		t.Fatalf("a Box with no exec directory lists %+v", got)
	}
}
