package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// deskOnly starts a throwaway container from the desk image under the name a task's desk has, with an empty /share
// the desk's user owns, and nothing else of the task.
func deskOnly(t *testing.T) (*Docker, domain.TaskID) {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	task := domain.TaskID("share")
	name := d.name(task, string(Desk))
	sh(t, "docker", "run", "-d", "--init", "--name", name, "--entrypoint", "sleep", testImages.Desk, "infinity")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	sh(t, "docker", "exec", "-u", "0", name, "sh", "-c", "mkdir -p /share && chown "+BoxUID+" /share")
	return d, task
}

// onDesk runs script in bash on the desk as its user.
func onDesk(t *testing.T, d *Docker, task domain.TaskID, script string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-u", BoxUID, d.name(task, string(Desk)), "bash", "-c", script)
}

func refusedWith(t *testing.T, err error, want string) {
	t.Helper()
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), want) {
		t.Fatalf("%v, want a refusal saying %q", err, want)
	}
}

// A folder of 257 files is refused at the 257th, before a file is hashed: one of them cannot be read.
func TestPublishScanRefusesThe257thFileBeforeHashingAny(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, "mkdir /share/many && cd /share/many && for i in $(seq 1 257); do echo $i > f$i; done && chmod 000 f1 f257")
	_, _, err := d.ShareFiles(context.Background(), task, "/share/many")
	refusedWith(t, err, "/share/many holds more than 256 files")
}

// A file over the 5 GiB one PUT takes is refused before it is hashed.
func TestPublishScanRefusesAFileOverWhatOnePutTakesBeforeHashingIt(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, "mkdir /share/big && echo hi > /share/big/index.html && truncate -s $((5 << 30 | 1)) /share/big/run.mp4")
	start := time.Now()
	_, _, err := d.ShareFiles(context.Background(), task, "/share/big")
	refusedWith(t, err, "run.mp4 is 5368709121 bytes, over the 5368709120")
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the refusal took %v: the file was read", took)
	}
}

// A scan still hashing at its deadline ends on the desk too, not only the docker exec that started it.
func TestPublishScanPastItsDeadlineEndsOnTheDesk(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, "mkdir /share/slow && for i in 1 2 3 4 5 6 7 8; do truncate -s 4G /share/slow/v$i; done")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, err := d.ShareFiles(ctx, task, "/share/slow"); err == nil {
		t.Fatal("32 GiB hashed in 2 s")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, err := exec.Command("docker", "exec", d.name(task, string(Desk)), "pgrep", "sha256sum").CombinedOutput()
		if err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("5 s after the deadline the desk still hashes: %s", left)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
