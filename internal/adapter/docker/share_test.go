package docker

import (
	"context"
	"errors"
	"io"
	"maps"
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
	sh(t, "docker", "exec", "-u", "0", name, "sh", "-c", "mkdir -p /share && chown "+DefaultBoxUID+" /share")
	return d, task
}

// onDesk runs script in bash on the desk as its user.
func onDesk(t *testing.T, d *Docker, task domain.TaskID, script string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-u", DefaultBoxUID, d.name(task, string(Desk)), "bash", "-c", script)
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

// The desk's own script lists only regular files below /share: a path that climbs out with .. or a link that points
// out is refused, a link or a FIFO below the folder is left out, and names with a newline or a leading dash are listed
// and read as they are.
func TestPublishScanOfTheRealDeskListsOnlyRegularFilesBelowTheShare(t *testing.T) {
	d, task := deskOnly(t)
	onDesk(t, d, task, `mkdir -p /share/page/real /share/elsewhere && cd /share/page &&
		printf page > index.html && printf dash > ./-n && printf nl > "$(printf 'two\nlines')" && printf deep > real/a.txt &&
		ln -s /etc/passwd passwd && ln -s /etc etc && ln -s real linked && mkfifo pipe &&
		printf other > /share/elsewhere/b.txt && ln -s /etc /share/out && ln -s /share/page /share/alias && mkfifo /share/fifo`)
	ctx := context.Background()
	dir, files, err := d.ShareFiles(ctx, task, "/share/page")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, f := range files {
		got[f.Path] = f.Size
	}
	want := map[string]int64{"index.html": 4, "-n": 4, "two\nlines": 2, "real/a.txt": 4}
	if dir != "/share/page" || !maps.Equal(got, want) {
		t.Errorf("listed %q %v, want /share/page %v", dir, got, want)
	}
	readsEach(t, d, task, "/share/page/", want)
	if dir, files, err := d.ShareFiles(ctx, task, "/share/alias"); err != nil || dir != "/share/page" || len(files) != len(want) {
		t.Errorf("a link to a folder below the share: %q, %d files, %v", dir, len(files), err)
	}
	refusesEach(t, d, task, map[string]string{
		"/share/../etc/passwd":  "is not below /share",
		"/share/page/../../etc": "is not below /share",
		"/share/out":            "is not below /share",
		"/share/page/passwd":    "is not below /share",
		"/share/page/etc":       "is not below /share",
		"/share/fifo":           "is no regular file or folder",
		"/share/missing":        "there is nothing at /share/missing",
		"/share":                "is not below /share",
	})
}

// readsEach reads each file of want below dir on the desk and wants its size.
func readsEach(t *testing.T, d *Docker, task domain.TaskID, dir string, want map[string]int64) {
	t.Helper()
	for name, size := range want {
		r, err := d.OpenShare(context.Background(), task, dir+name)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r)
		if err := r.Close(); err != nil || int64(len(body)) != size {
			t.Errorf("read %q: %q, %v", name, body, err)
		}
	}
}

// refusesEach wants a list of each path refused with what it says, and a read of it refused with nothing read.
func refusesEach(t *testing.T, d *Docker, task domain.TaskID, says map[string]string) {
	t.Helper()
	for path, why := range says {
		_, _, err := d.ShareFiles(context.Background(), task, path)
		if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), why) {
			t.Errorf("list %s: %v, want a refusal saying %q", path, err, why)
		}
		r, err := d.OpenShare(context.Background(), task, path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r)
		if err := r.Close(); !errors.Is(err, domain.ErrRefused) || len(body) > 0 {
			t.Errorf("read %s: %q, %v, want a refusal", path, body, err)
		}
	}
}
