package docker

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// mirrorFill is the git cache spike's fill, standing in for the adapter's own: a blobless bare mirror of every branch
// and tag, then the default tip's blobs it lacks, under the lock, with the state file written last.
const mirrorFill = `set -eu
url=$1 m=$2
cd "$m"
exec 9>>moor.lock
flock 9
if [ ! -f HEAD ]; then
	git init -q --bare .
	git config gc.auto 0; git config maintenance.auto false; git config fetch.writeCommitGraph false
	git config remote.origin.url "$url"
	git config remote.origin.promisor true
	git config remote.origin.partialclonefilter blob:none
	def=$(git ls-remote --symref origin HEAD | sed -n 's|^ref: refs/heads/\([^	]*\)	HEAD$|\1|p')
	git symbolic-ref HEAD "refs/heads/$def"
	git config remote.origin.fetch '+refs/heads/*:refs/heads/*'; git config --add remote.origin.fetch '+refs/tags/*:refs/tags/*'
fi
rm -f objects/pack/tmp_* objects/pack/.tmp-*
git fetch -q --prune --filter=blob:none origin
GIT_NO_LAZY_FETCH=1 git rev-list --objects --no-walk --missing=print HEAD | sed -n 's/^?//p' > moor-missing
if [ -s moor-missing ]; then git -c fetch.negotiationAlgorithm=noop fetch -q --no-tags --no-write-fetch-head --filter=blob:none origin --stdin < moor-missing; fi
echo "$(git rev-parse HEAD) $(date +%s)" > moor-mirror.tmp && mv moor-mirror.tmp moor-mirror`

// mirrorBound is acceptance test 1's bound on what a checkout with a fresh mirror may fetch from the forge.
const mirrorBound = 300_000

// cached is a served repository with three files of random bytes at its tip, so a checkout without a mirror fetches
// about three times kb kilobytes, and an older version of one of them that no checkout needs.
type cached struct {
	url, host, tip string
	repo           domain.Repo
	kb             int
}

func cacheSource(t *testing.T, kb int) cached {
	t.Helper()
	dir := t.TempDir()
	work := filepath.Join(dir, "app")
	git := func(args ...string) string {
		return sh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
	}
	random := func(name string) {
		b := make([]byte, kb<<10)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sh(t, "git", "init", "-q", "-b", "main", work)
	for i := range 3 {
		random("big" + strconv.Itoa(i) + ".bin")
	}
	git("add", ".")
	git("commit", "-qm", "first")
	random("big0.bin")
	git("add", ".")
	git("commit", "-qm", "second")
	sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(dir, "src", "example-org", "app.git"))
	host := serveGitEnv(t, filepath.Join(dir, "src"), filteringForge...)
	return cached{
		url: "http://" + host + "/example-org/app.git", host: host, tip: git("rev-parse", "HEAD"),
		repo: domain.Repo{Host: domain.RepoHost(host), Path: "example-org/app"}, kb: kb,
	}
}

// mirrorVolume makes the repository's mirror volume, owned by the Box user as a fill leaves it, and removes it after.
func mirrorVolume(t *testing.T, d *Docker, s cached) string {
	t.Helper()
	vol := domain.MirrorVolume(d.cfg.Prefix, s.repo)
	sh(t, "docker", "volume", "create", vol)
	t.Cleanup(func() { _, _ = exec.Command("docker", "volume", "rm", "-f", vol).CombinedOutput() })
	sh(t, "docker", "run", "--rm", "--user", "root", "-v", vol+":/m", "--entrypoint", "chown", testImages.Box, "1000:1000", "/m")
	return vol
}

func fillMirror(t *testing.T, vol string, s cached) {
	t.Helper()
	inMirror(t, vol, mirrorFill, s.url, "/m")
}

// inMirror runs script as the Box user with the mirror at /m and the arguments after it.
func inMirror(t *testing.T, vol, script string, args ...string) string {
	t.Helper()
	return sh(t, "docker", append([]string{
		"run", "--rm", "--user", "1000", "-e", "HOME=/tmp", "-v", vol + ":/m",
		"--entrypoint", "sh", testImages.Box, "-c", script, "sh",
	}, args...)...)
}

// readerTask starts a task with a desk and no Box, which a reader checkout then fills.
func readerTask(t *testing.T, d *Docker, id string, s cached) Key {
	t.Helper()
	key := Key{Task: domain.TaskID(id), Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: readPortal(t, s.host), BoxToken: "box.t", DeskToken: "desk.t", NoBox: true}); err != nil {
		t.Fatal(err)
	}
	return key
}

// offlineGit runs script in the task's work tree as the Box user in a container with no network, so any request to the
// forge fails it, and with no mirror mounted.
func offlineGit(t *testing.T, d *Docker, task domain.TaskID, script string) (string, error) {
	t.Helper()
	out, err := exec.Command("docker", "run", "--rm", "--network", "none", "--user", "1000", "-e", "HOME=/tmp", "-w", "/workspace",
		"-v", d.name(task, volWorkspace)+":/workspace", "--entrypoint", "sh", testImages.Box, "-c", script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// assertSelfContained fails the test unless the task's .git has no alternates, holds at least least bytes of objects,
// and answers status, log and fsck with no network.
func assertSelfContained(t *testing.T, d *Docker, task domain.TaskID, least int) {
	t.Helper()
	out, err := offlineGit(t, d, task, `set -e
if [ -e .git/objects/info/alternates ]; then echo "alternates: $(cat .git/objects/info/alternates)"; exit 1; fi
git status --porcelain
git log --oneline -5 >/dev/null
git fsck --no-progress --no-dangling
find .git/objects -type f -printf '%s\n' | awk '{s += $1} END {print "objects", s + 0}'`)
	if err != nil {
		t.Fatalf("the task's git with no mirror and no network: %v: %s", err, out)
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(out[strings.LastIndex(out, "objects "):], "objects "))
	if n < least {
		t.Fatalf("the task's .git holds %d bytes of objects, want at least %d copied in: %s", n, least, out)
	}
}

func checked(co CheckedOut) domain.GitCacheUse {
	return domain.NewGitCacheHit(domain.GitCacheFacts{}).Checked(co.Mirror, domain.GitCacheLimits{CheckoutBound: mirrorBound})
}

func TestACheckoutBorrowsTheMirrorThenKeepsItsObjectsWithNoMirrorInTheDeskOrBox(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	s := cacheSource(t, 400)
	vol := mirrorVolume(t, d, s)
	fillMirror(t, vol, s)
	key := readerTask(t, d, "gc1", s)
	ctx := context.Background()

	co, err := d.ReaderCheckout(ctx, key, Images{}, Checkout{URL: s.url, Host: s.host, Mirror: s.repo, MirrorBound: mirrorBound})
	if err != nil || co.What != "main at "+s.tip[:12] {
		t.Fatalf("the checkout with a mirror gave %q, %v, want main at %s", co.What, err, s.tip[:12])
	}
	t.Logf("with the mirror: %d bytes from the forge in %.2f s", co.Mirror.FetchedBytes, co.Mirror.Seconds)
	if m, use := co.Mirror, checked(co); m.Failed || m.FetchedBytes >= mirrorBound || m.MirrorPath != domain.MirrorMount(s.repo) || use.State() != domain.GitCacheHit {
		t.Fatalf("the checkout reports %+v, read as %s %q, want a hit under %d bytes from the forge", m, use.State(), use.Reason(), mirrorBound)
	}
	assertReaderMountsReadOnly(t, d, key, mirrorMount{vol, domain.MirrorMount(s.repo)})
	if err := d.Up(ctx, Spec{Key: key, Portal: readPortal(t, s.host), BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	if again, err := d.Checkout(ctx, key.Task, domain.MainBox, Checkout{URL: s.url, Host: s.host}); err != nil || again != co.What {
		t.Fatalf("the Box's checkout gave %q, %v, want the reader's %q kept", again, err, co.What)
	}
	if users := sh(t, "docker", "ps", "-a", "--filter", "volume="+vol, "--format", "{{.Names}}"); users != "" {
		t.Fatalf("containers mount the mirror after the checkout: %s", users)
	}
	sh(t, "docker", "volume", "rm", vol)
	assertSelfContained(t, d, key.Task, 3*s.kb<<10)
}

// assertReaderMountsReadOnly fails the test unless touch in the mirror, run as the reader runs, fails read-only.
func assertReaderMountsReadOnly(t *testing.T, d *Docker, key Key, m mirrorMount) {
	t.Helper()
	l, err := d.ensureNetworks(context.Background(), Spec{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	touch, err := exec.Command("docker", append(d.readerArgs(key, l, Images{}, m), "-c", "touch "+m.path+"/x")...).CombinedOutput()
	if err == nil || !strings.Contains(string(touch), "Read-only file system") {
		t.Fatalf("touch in the mirror from the reader gave %v: %s, want Read-only file system", err, touch)
	}
}

// brokenMirror is a mirror in one of the states the spike found, and what the domain's reason must hold for it.
type brokenMirror struct {
	name, task, breaks, why string
	fill, volume            bool
}

func TestACheckoutThatABrokenMirrorSpoilsIsDoneWithoutItAndNamesTheMirrorBroken(t *testing.T) {
	t.Parallel()
	for _, c := range []brokenMirror{
		{name: "no volume", task: "gcb1", why: "git complained about the mirror: moor: no mirror volume"},
		{name: "no finished mirror", task: "gcb2", volume: true, why: "holds no finished mirror"},
		{
			name: "truncated pack", task: "gcb3", volume: true, fill: true, why: "does not match index",
			breaks: `p=$(ls -S /m/objects/pack/*.pack | head -1); chmod u+w "$p"; truncate -s $(( $(stat -c %s "$p") / 2 )) "$p"`,
		},
		{
			name: "missing idx", task: "gcb4", volume: true, fill: true, why: "fetched",
			breaks: `p=$(ls -S /m/objects/pack/*.pack | head -1); rm -f "${p%.pack}.idx"`,
		},
		{
			name: "garbage in a pack", task: "gcb5", volume: true, fill: true, why: "failed with the mirror in place",
			breaks: `p=$(ls -S /m/objects/pack/*.pack | head -1); chmod u+w "$p"; dd if=/dev/urandom of="$p" bs=1k count=64 seek=$(( $(stat -c %s "$p") / 2048 )) conv=notrunc 2>/dev/null`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkoutPastBrokenMirror(t, c)
		})
	}
}

func checkoutPastBrokenMirror(t *testing.T, c brokenMirror) {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	s := cacheSource(t, 400)
	vol := domain.MirrorVolume(d.cfg.Prefix, s.repo)
	if c.volume {
		mirrorVolume(t, d, s)
	}
	if c.fill {
		fillMirror(t, vol, s)
	}
	if c.breaks != "" {
		inMirror(t, vol, c.breaks)
	}
	key := readerTask(t, d, c.task, s)
	co, err := d.ReaderCheckout(context.Background(), key, Images{}, Checkout{URL: s.url, Host: s.host, Mirror: s.repo, MirrorBound: mirrorBound})
	if err != nil || co.What != "main at "+s.tip[:12] {
		t.Fatalf("the checkout gave %q, %v, want it done without the mirror", co.What, err)
	}
	use := checked(co)
	t.Logf("%d bytes from the forge, read as %s: %s", co.Mirror.FetchedBytes, use.State(), use.Reason())
	if use.State() != domain.GitCacheBroken || !strings.Contains(use.Reason(), c.why) {
		t.Fatalf("the domain reads the checkout as %s: %q, want broken with %q; stderr %q", use.State(), use.Reason(), c.why, co.Mirror.Stderr)
	}
	if _, err := exec.Command("docker", "volume", "inspect", vol).CombinedOutput(); !c.volume && err == nil {
		t.Fatalf("the checkout made the missing mirror volume %s", vol)
	}
	assertSelfContained(t, d, key.Task, 3*s.kb<<10)
}

func TestAWarmBuildChecksOutFromTheMirrorInAReaderContainer(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	s := cacheSource(t, 400)
	fillMirror(t, mirrorVolume(t, d, s), s)
	dropWarm(t, d, "mirrored")
	b := WarmBuild{
		Key: "mirrored", Task: "wbm", Checkout: Checkout{URL: s.url, Host: s.host, Commit: s.tip, Mirror: s.repo, MirrorBound: mirrorBound},
		Setup: "test ! -e .git/objects/info/alternates && test -s big2.bin", Portal: readPortal(t, s.host), BoxToken: "box.t",
	}
	built, err := d.BuildWarmOutput(context.Background(), b)
	if err != nil || built.State.Commit != s.tip {
		t.Fatalf("a warm build with a mirror gave %+v, %v, want the tip %s", built.State, err, s.tip)
	}
	t.Logf("warm checkout with the mirror: %d bytes from the forge in %.2f s", built.Mirror.FetchedBytes, built.Mirror.Seconds)
	if use := checked(CheckedOut{Mirror: built.Mirror}); use.State() != domain.GitCacheHit || built.Mirror.MirrorPath == "" {
		t.Fatalf("the warm build's checkout reports %+v, read as %s: %s", built.Mirror, use.State(), use.Reason())
	}
}

func TestTheMirrorAddsUnderTwoSecondsToACheckoutOfASmallRepository(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	s := cacheSource(t, 1)
	key := readerTask(t, d, "gcs", s)
	ctx := context.Background()
	began := time.Now()
	if _, err := d.ReaderCheckout(ctx, key, Images{}, Checkout{URL: s.url, Host: s.host}); err != nil {
		t.Fatal(err)
	}
	cold := time.Since(began)
	if out, err := offlineGit(t, d, key.Task, "rm -rf .git"); err != nil {
		t.Fatalf("clear the work tree: %v: %s", err, out)
	}
	vol := mirrorVolume(t, d, s)
	began = time.Now()
	fillMirror(t, vol, s)
	filled := time.Since(began)
	began = time.Now()
	co, err := d.ReaderCheckout(ctx, key, Images{}, Checkout{URL: s.url, Host: s.host, Mirror: s.repo, MirrorBound: mirrorBound})
	cached := time.Since(began)
	if err != nil || checked(co).State() != domain.GitCacheHit {
		t.Fatalf("the checkout with the mirror gave %+v, %v", co, err)
	}
	t.Logf("cold checkout %s; with the mirror %s, after the spike's fill of %s", cold.Round(time.Millisecond), cached.Round(time.Millisecond), filled.Round(time.Millisecond))
	if extra := cached - cold; extra >= 2*time.Second {
		t.Fatalf("the checkout with the mirror took %s more than one without it, want under 2 s", extra.Round(time.Millisecond))
	}
}
