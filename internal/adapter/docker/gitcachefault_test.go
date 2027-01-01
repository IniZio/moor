package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestAFillThatWaitsPastItsBudgetBehindAnotherIsNotUsedAndSaysWhy(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gcw")
	wantState(t, fill(d, f, "gcw", domain.GitCacheLimits{}), domain.GitCacheFilled)
	holder := d.cfg.Prefix + "-hold-" + randomHex()
	hold := exec.Command("docker", "run", "--rm", "--name", holder, "--network", "none", "--user", DefaultBoxUID,
		"-v", domain.MirrorVolume(d.cfg.Prefix, DefaultBoxUID, mirrorRepo)+":/m", "-w", "/m", "--entrypoint", "flock", testImages.Box, "moor.lock", "sh", "-c", "echo held; sleep 60")
	out, err := hold.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := hold.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", holder).CombinedOutput(); _ = hold.Wait() })
	if _, err := out.Read(make([]byte, 5)); err != nil {
		t.Fatalf("the lock holder never held: %v", err)
	}
	began := time.Now()
	use, err := d.FillGitCache(context.Background(), GitFill{Key: Key{Task: "gcw", Run: 1, Gen: 1}, Repo: mirrorRepo, URL: f.url, Wait: 2 * time.Second})
	if took := time.Since(began); err != nil || use.State() != domain.GitCacheNotUsed || !strings.Contains(use.Reason(), "another start was filling the mirror for more than 2 s") || took > 20*time.Second {
		t.Fatalf("a fill behind a held lock gave %s %q, %v after %s, want not used within its budget", use.State(), use.Reason(), err, took.Round(time.Second))
	}
}

func TestAFillThatACorruptMirrorFailsSaysBrokenAndAFillAfterItsRemovalStartsAfresh(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gcx")
	lim := domain.DefaultGitCacheLimits()
	wantState(t, fill(d, f, "gcx", lim), domain.GitCacheFilled)
	if out, err := inMirror(t, d, true, `p=$(ls -S objects/pack/*.pack | head -1); chmod u+w "$p"; truncate -s $(( $(stat -c %s "$p") / 2 )) "$p"`); err != nil {
		t.Fatalf("truncate the pack: %v: %s", err, out)
	}
	broken := fill(d, f, "gcx", lim)
	t.Logf("a fill of a mirror with a truncated pack: %s", broken.Detail())
	wantState(t, broken, domain.GitCacheBroken)
	if got, err := d.RemoveGitCache(context.Background(), []domain.Repo{mirrorRepo}); err != nil || len(got.Gone) != 1 {
		t.Fatalf("remove the broken mirror: %+v, %v", got, err)
	}
	wantState(t, fill(d, f, "gcx", lim), domain.GitCacheFilled)
}
