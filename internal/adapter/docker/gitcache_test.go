package docker

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// mirrorRepo is the repository the git cache tests mirror, as the task's own: readPortal allows it.
var mirrorRepo = domain.Repo{Host: "github.com", Path: "example-org/app"}

const (
	fileBytes = 16 << 10
	tipFiles  = 40
)

// mirrorForge serves a repository of random files whose history holds far more blob bytes than its tip, with
// branches, tags and a pull-request ref. It counts the bytes it sends and can send them slowly.
type mirrorForge struct {
	url, host, bare, work string
	prCommit              string
	sent                  atomic.Int64
	rate                  atomic.Int64
}

func newMirrorForge(t *testing.T) *mirrorForge {
	t.Helper()
	dir := t.TempDir()
	f := &mirrorForge{work: filepath.Join(dir, "work"), bare: filepath.Join(dir, "src", "example-org", "app.git")}
	sh(t, "git", "init", "-q", "-b", "main", f.work)
	for i := range 30 {
		changed := tipFiles
		if i > 0 {
			changed = 12
		}
		f.commit(t, "c"+strconv.Itoa(i), randomFiles(t, f.work, (i*7)%tipFiles, changed)...)
		switch i {
		case 10, 20:
			f.git(t, "branch", "topic-"+strconv.Itoa(i))
		case 5, 15, 25:
			f.git(t, "tag", "-a", "v"+strconv.Itoa(i), "-m", "release")
		}
	}
	f.git(t, "checkout", "-q", "-b", "pr", "main")
	f.commit(t, "pull request", randomFiles(t, f.work, 0, 1)...)
	f.prCommit = f.git(t, "rev-parse", "HEAD")
	f.git(t, "checkout", "-q", "main")
	sh(t, "git", "clone", "-q", "--bare", f.work, f.bare)
	sh(t, "git", "-C", f.bare, "update-ref", "refs/pull/1/head", f.prCommit)
	sh(t, "git", "-C", f.bare, "update-ref", "-d", "refs/heads/pr")
	sh(t, "git", "-C", f.bare, "gc", "-q")
	f.host = f.serve(t, filepath.Join(dir, "src"))
	f.url = "http://" + f.host + "/example-org/app.git"
	return f
}

func (f *mirrorForge) git(t *testing.T, args ...string) string {
	t.Helper()
	return sh(t, "git", append([]string{"-C", f.work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
}

func (f *mirrorForge) commit(t *testing.T, msg string, files ...string) {
	t.Helper()
	f.git(t, append([]string{"add"}, files...)...)
	f.git(t, "commit", "-qm", msg)
}

// push commits n new random files on main and publishes them to the served repository.
func (f *mirrorForge) push(t *testing.T, n int) {
	t.Helper()
	f.commit(t, "more", randomFiles(t, f.work, 100, n)...)
	sh(t, "git", "-C", f.work, "push", "-q", f.bare, "main")
}

// randomFiles writes n files of random bytes, which no compression shrinks, from file number first on.
func randomFiles(t *testing.T, dir string, first, n int) []string {
	t.Helper()
	var names []string
	for i := range n {
		name := "f" + strconv.Itoa(first+i)
		b := make([]byte, fileBytes)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func (f *mirrorForge) serve(t *testing.T, root string) string {
	t.Helper()
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(sh(t, "git", "--exec-path"), "git-http-backend"), InheritEnv: []string{"PATH"},
		Env: append([]string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, filteringForge...),
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backend.ServeHTTP(&countingWriter{ResponseWriter: w, f: f}, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// countingWriter counts what the forge sends, in pieces of 4 KiB paced to the forge's rate when it has one.
type countingWriter struct {
	http.ResponseWriter
	f *mirrorForge
}

func (w *countingWriter) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		piece := b[:min(len(b), 4096)]
		m, err := w.ResponseWriter.Write(piece)
		n += m
		w.f.sent.Add(int64(m))
		if err != nil {
			return n, fmt.Errorf("send: %w", err)
		}
		if rate := w.f.rate.Load(); rate > 0 {
			if fl, ok := w.ResponseWriter.(http.Flusher); ok {
				fl.Flush()
			}
			time.Sleep(time.Duration(int64(m) * int64(time.Second) / rate))
		}
		b = b[m:]
	}
	return n, nil
}

// fullPack is the bytes of the served repository's packs: every object of its history.
func (f *mirrorForge) fullPack(t *testing.T) int64 {
	t.Helper()
	var n int64
	packs, _ := filepath.Glob(filepath.Join(f.bare, "objects", "pack", "*.pack"))
	for _, p := range packs {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		n += st.Size()
	}
	return n
}

// upForMirror brings up a task with no Box whose Box egress proxy reads the forge, and drops the mirror at the end.
func upForMirror(t *testing.T, d *Docker, f *mirrorForge, tasks ...domain.TaskID) {
	t.Helper()
	portal := readPortal(t, f.host)
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "volume", "rm", "-f", domain.MirrorVolume(d.cfg.Prefix, mirrorRepo)).CombinedOutput()
	})
	var wg sync.WaitGroup
	errs := make([]error, len(tasks))
	for i, task := range tasks {
		key := Key{Task: task, Run: 1, Gen: 1}
		t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: task, Run: 99, Gen: 99}) })
		wg.Go(func() {
			errs[i] = d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", NoBox: true})
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func fill(d *Docker, f *mirrorForge, task domain.TaskID, lim domain.GitCacheLimits) domain.GitCacheUse {
	use, err := d.FillGitCache(context.Background(), GitFill{Key: Key{Task: task, Run: 1, Gen: 1}, Repo: mirrorRepo, URL: f.url, Limits: lim})
	if err != nil {
		return domain.NewGitCacheNotUsed("the request was refused: " + err.Error())
	}
	return use
}

// inMirror runs a shell script in the mirror as the Box user, with the volume read-only unless rw.
func inMirror(t *testing.T, d *Docker, rw bool, script string) (string, error) {
	t.Helper()
	mount := domain.MirrorVolume(d.cfg.Prefix, mirrorRepo) + ":/m"
	if !rw {
		mount += ":ro"
	}
	out, err := exec.Command("docker", "run", "--rm", "--name", d.cfg.Prefix+"-peek-"+randomHex(), "--network", "none", "--user", "1000",
		"-v", mount, "-w", "/m", "--entrypoint", "sh", testImages.Box, "-c", script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func wantState(t *testing.T, use domain.GitCacheUse, want domain.GitCacheState) {
	t.Helper()
	if use.State() != want {
		t.Fatalf("the fill was %q (%s), want %q", use.State(), use.Detail(), want)
	}
}

func TestAFirstFillFetchesWhatAColdCheckoutDoesAndARefreshOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gc1")
	lim := domain.DefaultGitCacheLimits()

	if _, err := d.ReaderCheckout(context.Background(), Key{Task: "gc1", Run: 1, Gen: 1}, Images{}, Checkout{URL: f.url, Host: f.host}); err != nil {
		t.Fatalf("the cold checkout: %v", err)
	}
	cold := f.sent.Swap(0)
	first := fill(d, f, "gc1", lim)
	wantState(t, first, domain.GitCacheFilled)
	assertFirstFill(t, f, first, cold, f.sent.Swap(0))
	if got, err := inMirror(t, d, false, "git for-each-ref refs/pull; git cat-file -e "+f.prCommit+" 2>/dev/null && echo has-pr-commit; true"); err != nil || got != "" {
		t.Errorf("the mirror holds %q, %v, want no pull-request ref or object", got, err)
	}
	assertHitFetchesNoPack(t, f, first, fill(d, f, "gc1", lim))

	f.push(t, 3)
	refreshed := fill(d, f, "gc1", lim)
	wantState(t, refreshed, domain.GitCacheRefreshed)
	if sent := f.sent.Swap(0); sent < 3*fileBytes || sent > 3*fileBytes+32<<10 {
		t.Errorf("a refresh after one commit of 3 files of %d bytes made the forge send %d bytes, want those files and little more", fileBytes, sent)
	}
	if tip := f.git(t, "rev-parse", "HEAD"); string(refreshed.Facts().Tip) != tip {
		t.Errorf("the refreshed mirror is at %s, the forge at %s", refreshed.Facts().Tip, tip)
	}
	// A checkout copies the mirror's packs alone, so a refresh must leave no loose object behind.
	if loose, err := inMirror(t, d, false, "find objects -path 'objects/[0-9a-f][0-9a-f]/*' -type f | wc -l"); err != nil || loose != "0" {
		t.Errorf("after a refresh of one small commit the mirror holds %s loose objects, %v, want none", loose, err)
	}
	assertListedIdle(t, d, refreshed.Facts())
}

func assertFirstFill(t *testing.T, f *mirrorForge, first domain.GitCacheUse, cold, filled int64) {
	t.Helper()
	if ratio := float64(filled) / float64(cold); ratio < 0.95 || ratio > 1.05 {
		t.Errorf("the first fill fetched %d bytes, a cold checkout %d: %.3f of it, want within 5%%", filled, cold, ratio)
	}
	if got := first.Facts().FillBytes; got < filled*9/10 || got > filled {
		t.Errorf("the fill reports %d bytes fetched, the forge sent %d", got, filled)
	}
	full := f.fullPack(t)
	if ratio := float64(first.Facts().SizeBytes) / float64(full); ratio >= 0.45 {
		t.Errorf("the mirror holds %d bytes, %.2f of the full pack's %d, want under 0.45", first.Facts().SizeBytes, ratio, full)
	}
	t.Logf("cold checkout %d B, first fill %d B in %.2f s, mirror %d B of a %d B pack", cold, filled, first.Facts().FillSeconds, first.Facts().SizeBytes, full)
}

func assertHitFetchesNoPack(t *testing.T, f *mirrorForge, first, again domain.GitCacheUse) {
	t.Helper()
	wantState(t, again, domain.GitCacheHit)
	if again.Facts().FillBytes != 0 || again.Facts().Packs != first.Facts().Packs {
		t.Errorf("a refresh at the same tip fetched %d bytes into %d packs, want none and still %d", again.Facts().FillBytes, again.Facts().Packs, first.Facts().Packs)
	}
	if sent := f.sent.Swap(0); sent >= fileBytes {
		t.Errorf("a refresh at the same tip made the forge send %d bytes, want only the ref advertisement", sent)
	}
	if again.Facts().FirstFillSeconds != first.Facts().FillSeconds {
		t.Errorf("the hit says the first fill took %.3f s, it took %.3f s", again.Facts().FirstFillSeconds, first.Facts().FillSeconds)
	}
}

func assertListedIdle(t *testing.T, d *Docker, want domain.GitCacheFacts) {
	t.Helper()
	listed, err := d.ListGitCache(context.Background())
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed %+v, %v, want one mirror", listed, err)
	}
	row := listed[0].Row
	if listed[0].Busy || row.Repo != mirrorRepo || row.Branch != "main" || row.Tip != want.Tip || row.SizeBytes <= 0 ||
		row.Packs != want.Packs || time.Since(row.UsedAt) > time.Minute || row.Failure != "" {
		t.Errorf("listed %+v, want the idle mirror of %s at %s with its size, packs and last use", listed[0], domain.MirrorKey(mirrorRepo), want.Tip)
	}
}

func TestAFillPastThePackLimitRunsGCAndKeepsTheMirrorWhole(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gc5")
	lim := domain.GitCacheLimits{MaxPacks: 3}
	wantState(t, fill(d, f, "gc5", lim), domain.GitCacheFilled)
	f.push(t, 1)
	if use := fill(d, f, "gc5", lim); use.State() != domain.GitCacheRefreshed || use.Facts().Packs != 1 {
		t.Fatalf("a refresh past %d packs gave %q with %d packs, want one pack after gc", lim.MaxPacks, use.State(), use.Facts().Packs)
	}
	if got, err := inMirror(t, d, false, "git fsck --connectivity-only 2>&1 && echo ok"); err != nil || !strings.HasSuffix(got, "ok") {
		t.Errorf("fsck after gc: %q, %v", got, err)
	}
}

func TestAFillUnderTheFreeFloorIsSkippedAndSaysHowMuchIsFree(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gc2")
	full := domain.GitCacheLimits{FreeFloor: 1 << 60}
	use := fill(d, f, "gc2", full)
	if use.State() != domain.GitCacheSkipped || use.FreeBytes() <= 0 || use.Used() || f.sent.Load() != 0 {
		t.Fatalf("a fill under the floor gave %q, %d bytes free, used %v, with %d bytes sent: %s", use.State(), use.FreeBytes(), use.Used(), f.sent.Load(), use.Detail())
	}
	t.Log(use.Line())
	wantState(t, fill(d, f, "gc2", domain.GitCacheLimits{}), domain.GitCacheFilled)
	if use := fill(d, f, "gc2", full); use.State() != domain.GitCacheSkipped || !use.Used() {
		t.Fatalf("a fill of a whole mirror under the floor gave %q, used %v, want it skipped and the mirror used as it stands", use.State(), use.Used())
	}
}

// holdLock runs a container that holds the mirror's fill lock until it is removed.
func holdLock(t *testing.T, d *Docker) string {
	t.Helper()
	name := d.cfg.Prefix + "-holder"
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", name).CombinedOutput() })
	sh(t, "docker", "run", "-d", "--name", name, "--network", "none", "--user", "1000", "-v", domain.MirrorVolume(d.cfg.Prefix, mirrorRepo)+":/m",
		"--entrypoint", "sh", testImages.Box, "-c", "exec 9>>/m/"+domain.GitCacheLockFile+"; flock 9; touch /tmp/held; exec sleep 600")
	waitFor(t, "the lock taken", func() bool { return exec.Command("docker", "exec", name, "test", "-f", "/tmp/held").Run() == nil })
	return name
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestTwoStartsTogetherMakeOneFillAndAMirrorInUseIsBusyAndKept(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	tasks := []domain.TaskID{"gc3", "gc4"}
	upForMirror(t, d, f, tasks...)
	if err := d.ensureMirrorVolume(context.Background(), mirrorRepo, domain.MirrorVolume(d.cfg.Prefix, mirrorRepo), testImages.Box); err != nil {
		t.Fatal(err)
	}
	holder := holdLock(t, d)
	uses := make([]domain.GitCacheUse, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Go(func() { uses[i] = fill(d, f, task, domain.DefaultGitCacheLimits()) })
		waitFor(t, "the fill of "+string(task)+" to start", func() bool {
			return sh(t, "docker", "ps", "-q", "--filter", "name="+d.name(task, gitFillPart)) != ""
		})
	}
	assertFillsAreNoParts(t, d)
	listed, err := d.ListGitCache(context.Background())
	if err != nil || len(listed) != 1 || !listed[0].Busy || listed[0].Row.Failure != "" {
		t.Fatalf("listed %+v, %v while fills wait, want the mirror busy and no failure", listed, err)
	}
	assertRemoval(t, d, "a mirror fills wait on", 1, 0)

	sh(t, "docker", "rm", "-f", holder)
	wg.Wait()
	states := []domain.GitCacheState{uses[0].State(), uses[1].State()}
	if !slices.Contains(states, domain.GitCacheFilled) || !slices.Contains(states, domain.GitCacheHit) {
		t.Fatalf("two starts together gave %q and %q, want one first fill and one hit: %s / %s", states[0], states[1], uses[0].Detail(), uses[1].Detail())
	}
	if one, sent := max(uses[0].Facts().FillBytes, uses[1].Facts().FillBytes), f.sent.Load(); sent > one+one/10 {
		t.Errorf("two starts made the forge send %d bytes, one fill fetches %d", sent, one)
	}

	stopped := d.cfg.Prefix + "-stopped"
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", stopped).CombinedOutput() })
	sh(t, "docker", "create", "--name", stopped, "-v", domain.MirrorVolume(d.cfg.Prefix, mirrorRepo)+":/m:ro", testImages.Box)
	assertRemoval(t, d, "a mirror a stopped container mounts", 1, 0)
	sh(t, "docker", "rm", stopped)
	assertRemoval(t, d, "an idle mirror", 0, 1)
	if listed, err := d.ListGitCache(context.Background()); err != nil || len(listed) != 0 || exists("volume", domain.MirrorVolume(d.cfg.Prefix, mirrorRepo)) {
		t.Errorf("after removal listed %+v, %v", listed, err)
	}
}

// assertFillsAreNoParts fails the test if a task lists a container that is not one of its parts.
func assertFillsAreNoParts(t *testing.T, d *Docker) {
	t.Helper()
	tasks, err := d.List(context.Background())
	if err != nil || len(tasks) != 2 {
		t.Fatalf("listed %d tasks, %v, want 2", len(tasks), err)
	}
	for _, task := range tasks {
		if i := slices.IndexFunc(task.Containers, func(c Container) bool { return !slices.Contains(deskParts, c.Part) }); i >= 0 {
			t.Errorf("task %s lists %s (%s) as one of its parts while it waits for the fill lock", task.Key.Task, task.Containers[i].Name, task.Containers[i].Part)
		}
	}
}

func assertRemoval(t *testing.T, d *Docker, what string, busy, gone int) {
	t.Helper()
	got, err := d.RemoveGitCache(context.Background(), []domain.Repo{mirrorRepo})
	if err != nil || len(got.Busy) != busy || len(got.Gone) != gone {
		t.Fatalf("removing %s gave %+v, %v, want %d busy and %d gone", what, got, err, busy, gone)
	}
}

// killFillMidway starts a fill with the forge at 100 KB/s and kills its container once the forge has sent past bytes more.
func killFillMidway(t *testing.T, d *Docker, f *mirrorForge, task domain.TaskID, past int64) domain.GitCacheUse {
	t.Helper()
	f.rate.Store(100 << 10)
	defer f.rate.Store(0)
	from := f.sent.Load()
	done := make(chan domain.GitCacheUse)
	go func() { done <- fill(d, f, task, domain.GitCacheLimits{}) }()
	waitFor(t, "the fill to fetch", func() bool { return f.sent.Load()-from > past })
	sh(t, "docker", "kill", "-s", "KILL", d.name(task, gitFillPart))
	return <-done
}

func TestAKilledFillLeavesAMirrorTheNextFillRepairs(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	f := newMirrorForge(t)
	upForMirror(t, d, f, "gc6")
	if use := killFillMidway(t, d, f, "gc6", 200<<10); use.State() != domain.GitCacheNotUsed {
		t.Fatalf("a killed first fill gave %q, want not used with a reason", use.State())
	}
	if _, err := inMirror(t, d, true, "mkdir -p refs/heads && touch refs/heads/main.lock"); err != nil {
		t.Fatal(err)
	}
	first := fill(d, f, "gc6", domain.GitCacheLimits{})
	wantState(t, first, domain.GitCacheFilled)
	assertWhole(t, d)

	f.push(t, 30)
	if use := killFillMidway(t, d, f, "gc6", 150<<10); use.State() != domain.GitCacheNotUsed {
		t.Fatalf("a killed refresh gave %q, want not used", use.State())
	}
	if got, err := inMirror(t, d, false, "ls moor-mirror*"); err != nil || got != "moor-mirror.prev" {
		t.Fatalf("a killed refresh left %q, %v, want the state file moved aside", got, err)
	}
	repaired := fill(d, f, "gc6", domain.GitCacheLimits{})
	wantState(t, repaired, domain.GitCacheRefreshed)
	if repaired.Facts().FirstFillSeconds != first.Facts().FillSeconds || string(repaired.Facts().Tip) != f.git(t, "rev-parse", "HEAD") {
		t.Errorf("the repair says first fill %.3f s at %s, want %.3f s at the forge's tip", repaired.Facts().FirstFillSeconds, repaired.Facts().Tip, first.Facts().FillSeconds)
	}
	assertWhole(t, d)
}

// assertWhole fails the test unless the mirror passes fsck, holds no stale lock and has its state file.
func assertWhole(t *testing.T, d *Docker) {
	t.Helper()
	got, err := inMirror(t, d, false, "git fsck --connectivity-only >/dev/null 2>&1 && echo fsck-ok; find . -name '*.lock' ! -name moor.lock; ls moor-mirror*")
	if err != nil || got != "fsck-ok\nmoor-mirror" {
		t.Fatalf("the mirror shows %q, %v, want fsck ok, no lock and the state file", got, err)
	}
}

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
	hold := exec.Command("docker", "run", "--rm", "--name", holder, "--network", "none", "--user", "1000",
		"-v", domain.MirrorVolume(d.cfg.Prefix, mirrorRepo)+":/m", "-w", "/m", "--entrypoint", "flock", testImages.Box, "moor.lock", "sh", "-c", "echo held; sleep 60")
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
