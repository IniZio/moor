package docker

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// filteringForge is the git settings of a forge that serves a blobless clone and any object by its hash, as GitHub does.
var filteringForge = []string{
	"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=uploadpack.allowFilter", "GIT_CONFIG_VALUE_0=true",
	"GIT_CONFIG_KEY_1=uploadpack.allowAnySHA1InWant", "GIT_CONFIG_VALUE_1=true",
}

// history is a served repository app with a submodule lib, each with two commits: the first one's file text is not
// in the second. old are the first commits and oldBlob the blobs only they hold.
type history struct {
	url, host                  string
	appTip, appOld, appOldBlob string
	libOld, libOldBlob         string
}

func historySource(t *testing.T) history {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "src", "example-org")
	h := history{host: serveGitEnv(t, filepath.Join(dir, "src"), filteringForge...)}
	repo := func(name string) (func(...string) string, string) {
		work := filepath.Join(dir, name)
		sh(t, "git", "init", "-q", "-b", "main", work)
		return func(args ...string) string {
			return sh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
		}, work
	}
	publish := func(name, work string) { sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(root, name+".git")) }

	lib, libWork := repo("lib")
	writeFile(t, filepath.Join(libWork, "lib.txt"), "first lib text\n")
	lib("add", "lib.txt")
	lib("commit", "-qm", "first")
	h.libOld = lib("rev-parse", "HEAD")
	h.libOldBlob = lib("rev-parse", "HEAD:lib.txt")
	writeFile(t, filepath.Join(libWork, "lib.txt"), "second lib text\n")
	lib("add", "lib.txt")
	lib("commit", "-qm", "second")
	publish("lib", libWork)

	app, appWork := repo("app")
	writeFile(t, filepath.Join(appWork, ".gitmodules"), "[submodule \"lib\"]\n\tpath = lib\n\turl = ../lib.git\n")
	writeFile(t, filepath.Join(appWork, "data.txt"), "first app text\n")
	app("add", ".gitmodules", "data.txt")
	app("update-index", "--add", "--cacheinfo", "160000,"+lib("rev-parse", "HEAD")+",lib")
	app("commit", "-qm", "first")
	h.appOld = app("rev-parse", "HEAD")
	h.appOldBlob = app("rev-parse", "HEAD:data.txt")
	writeFile(t, filepath.Join(appWork, "data.txt"), "second app text\n")
	app("add", "data.txt")
	app("commit", "-qm", "second")
	h.appTip = app("rev-parse", "HEAD")
	publish("app", appWork)
	h.url = "http://" + h.host + "/example-org/app.git"
	return h
}

// missingIn lists the objects a work tree's history names and its store lacks, without fetching any.
func missingIn(t *testing.T, box, dir string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "git -C "+dir+" rev-list --objects --all --missing=print | grep '^?' || true")
}

func TestAColdCheckoutFetchesNoOldBlobsAndReadsOneLaterThroughTheProxy(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	h := historySource(t)
	portal := readPortal(t, h.host, "example-org/lib")
	key := Key{Task: "pc1", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatal(err)
	}
	box := d.name(key.Task, string(Box))
	if _, err := d.Checkout(context.Background(), key.Task, domain.MainBox, Checkout{URL: h.url, Host: h.host, Commit: h.appTip}); err != nil {
		t.Fatalf("checkout: %v", err)
	}
	assertTipFilesCheckedOut(t, box)
	assertOldBlobsLeftOnForge(t, box, h)
	readOldFileThroughProxy(t, d, key.Task, oldRead{"/workspace", h.appOld, "data.txt", "first app text"})
	readOldFileThroughProxy(t, d, key.Task, oldRead{"/workspace/lib", h.libOld, "lib.txt", "first lib text"})
	if got := missingIn(t, box, "/workspace"); strings.Contains(got, "?"+h.appOldBlob) {
		t.Errorf("the blob read through the proxy is still missing: %q", got)
	}
}

func assertTipFilesCheckedOut(t *testing.T, box string) {
	t.Helper()
	for path, want := range map[string]string{"/workspace/data.txt": "second app text", "/workspace/lib/lib.txt": "second lib text"} {
		if got := sh(t, "docker", "exec", box, "cat", path); got != want {
			t.Fatalf("%s holds %q, want %q", path, got, want)
		}
	}
}

func assertOldBlobsLeftOnForge(t *testing.T, box string, h history) {
	t.Helper()
	for repo, blob := range map[string]string{"/workspace": h.appOldBlob, "/workspace/lib": h.libOldBlob} {
		if got := missingIn(t, box, repo); !strings.Contains(got, "?"+blob) {
			t.Errorf("%s holds the blob %s of a commit the checkout did not need, want it left on the forge: missing are %q", repo, blob, got)
		}
	}
}

// oldRead names a file of an old commit in a repository and the text it must hold.
type oldRead struct{ repo, commit, file, want string }

func readOldFileThroughProxy(t *testing.T, d *Docker, task domain.TaskID, r oldRead) {
	t.Helper()
	out, err := inBox(d, task, "cd "+r.repo+" && git show "+r.commit+":"+r.file)
	if err != nil || !strings.HasSuffix(out, r.want) {
		t.Fatalf("git show %s:%s in %s gave %q, %v, want %q fetched through the proxy", r.commit, r.file, r.repo, out, err, r.want)
	}
}

func TestAWarmBuildOfABloblessCloneRunsSetupThatReadsHistory(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	h := historySource(t)
	dropWarm(t, d, "blobless")
	setup := "git show " + h.appOld + ":data.txt | grep -q 'first app text' && git -C lib show " + h.libOld + ":lib.txt | grep -q 'first lib text'"
	b := WarmBuild{
		Key: "blobless", Task: "wbb", Checkout: Checkout{URL: h.url, Host: h.host, Commit: h.appTip}, Setup: setup,
		Portal: readPortal(t, h.host, "example-org/lib"), BoxToken: "box.t",
	}
	if ws, err := d.BuildWarm(context.Background(), b); err != nil || ws.Commit != h.appTip {
		t.Fatalf("a build whose setup reads old blobs gave %+v, %v, want the tip %s", ws, err, h.appTip)
	}
}
