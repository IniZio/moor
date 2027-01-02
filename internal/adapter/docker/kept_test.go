package docker

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const keptSetup = `set -e
head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n' > .env
cp .env "$HOME/.cache/built-env"
mkdir -p node_modules/pkg target lib/cache out
echo dep > node_modules/pkg/index.js
ln -s pkg/index.js node_modules/link
chown 1000 node_modules/pkg/index.js
ln node_modules/pkg/index.js node_modules/pkg/twin.js
touch -d @1000000000 node_modules/pkg
for f in target/keep target/made lib/cache/made out/made conf/local.key settings.local .npmrc; do echo saved > $f; done
echo untracked > notes.txt
`

const keptIgnore = ".env\nnode_modules/\ntarget/\nout/\n*.key\nsettings.local\n.npmrc\n"

type keptSource struct{ url, host, main, pull string }

// keptRepo has a submodule with an ignore file of its own, and a pull request that ignores nothing, tracks paths setup
// makes and puts symbolic links that leave the checkout where it has others.
func keptRepo(t *testing.T) keptSource {
	t.Helper()
	dir := t.TempDir()
	host := serveGit(t, filepath.Join(dir, "src"))
	git := func(repo string, args ...string) string {
		return sh(t, "git", append([]string{"-C", filepath.Join(dir, repo), "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
	}
	commit := func(repo string, files map[string]string) string {
		for f, text := range files {
			sh(t, "mkdir", "-p", filepath.Dir(filepath.Join(dir, repo, f)))
			writeFile(t, filepath.Join(dir, repo, f), text)
		}
		git(repo, "add", "-f", "-A")
		git(repo, "commit", "-qm", "seed")
		return git(repo, "rev-parse", "HEAD")
	}
	for _, repo := range []string{"lib", "shop"} {
		sh(t, "git", "init", "-q", "-b", "main", filepath.Join(dir, repo))
	}
	lib := commit("lib", map[string]string{"lib.txt": "lib", ".gitignore": "cache/\n"})
	git("shop", "update-index", "--add", "--cacheinfo", "160000,"+lib+",lib")
	s := keptSource{url: "http://" + host + "/shop.git", host: host}
	sh(t, "mkdir", filepath.Join(dir, "shop", "lib"))
	s.main = commit("shop", map[string]string{
		".gitmodules": "[submodule \"lib\"]\n\tpath = lib\n\turl = http://" + host + "/lib.git\n",
		".gitignore":  keptIgnore, "setup.sh": keptSetup, "conf/tracked": "main",
	})
	git("shop", "checkout", "-q", "-b", "pull")
	git("shop", "rm", "-rq", "conf")
	sh(t, "ln", "-s", "../outside", filepath.Join(dir, "shop", "conf"))
	sh(t, "ln", "-s", "/workspace/outside", filepath.Join(dir, "shop", "out"))
	sh(t, "ln", "-s", "../outside/planted", filepath.Join(dir, "shop", ".npmrc"))
	s.pull = commit("shop", map[string]string{".gitignore": "", "target/keep": "pull", "settings.local": "pull"})
	for _, repo := range []string{"lib", "shop"} {
		sh(t, "git", "clone", "-q", "--bare", filepath.Join(dir, repo), filepath.Join(dir, "src", repo+".git"))
	}
	return s
}

func (s keptSource) at(commit string) Checkout {
	return Checkout{URL: s.url, Host: s.host, Commit: commit, Dir: "shop"}
}

type keptRig struct {
	d      *Docker
	portal string
	src    keptSource
	ws     domain.WarmState
}

func builtKept(t *testing.T) keptRig {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	r := keptRig{d: d, src: keptRepo(t)}
	r.portal, _ = fakePortal(t, r.src.host)
	dropWarm(t, d, "kept")
	b := WarmBuild{Key: "kept", Task: "wbk", Checkout: r.src.at(r.src.main), Setup: "sh setup.sh", Portal: r.portal, BoxToken: "box.t"}
	if r.ws, err = d.BuildWarm(context.Background(), b); err != nil {
		t.Fatalf("build: %v", err)
	}
	return r
}

func (r keptRig) box(t *testing.T, task domain.TaskID, commit string) string {
	t.Helper()
	box := upWarm(t, r.d, r.portal, task, r.ws)
	if _, err := r.d.Checkout(context.Background(), task, domain.MainBox, r.src.at(commit)); err != nil {
		t.Fatalf("check out: %v", err)
	}
	inTree(t, box, "mkdir -p /workspace/outside")
	return box
}

func (r keptRig) setup(t *testing.T, task domain.TaskID, line string) string {
	t.Helper()
	out, err := r.d.SetupIn(context.Background(), task, domain.MainBox, "shop", line, nil)
	if err != nil {
		t.Fatalf("set up: %v", err)
	}
	return out
}

func inTree(t *testing.T, box, script string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-u", DefaultBoxUID, "-w", "/workspace/shop", box, "sh", "-c", script)
}

func holds(t *testing.T, box string, want map[string]string) {
	t.Helper()
	for script, text := range want {
		if got := inTree(t, box, script); got != text {
			t.Errorf("%s gives %q, want %q", script, got, text)
		}
	}
}

func TestABoxFromAWarmStateGetsBackTheIgnoredFilesSetupMade(t *testing.T) {
	t.Parallel()
	r := builtKept(t)
	t.Run("the default branch gets every one, once", func(t *testing.T) { putBackOnce(t, r) })
	t.Run("a pull request keeps its own paths and nothing leaves its checkout", func(t *testing.T) { pullKeepsItsOwn(t, r) })
	t.Run("a run cut short is finished by the next", func(t *testing.T) { putBackAfterACut(t, r) })
	t.Run("a Box's writes reach no later Box", func(t *testing.T) { writesStayInTheirBox(t, r) })
	t.Run("the state holds no password, host key or setup marker", func(t *testing.T) { keepsNoSecret(t, r) })
}

func putBackOnce(t *testing.T, r keptRig) {
	box := r.box(t, "k1", r.src.main)
	told := "moor: put back from setup at " + r.src.main + ", as this checkout had none: .env, .npmrc, conf/local.key, lib/cache, node_modules, out, settings.local, target"
	if out := r.setup(t, "k1", "cat target/made"); out != told+"\nsaved" {
		t.Errorf("setup gave %q, want it to start with %q", out, told)
	}
	holds(t, box, map[string]string{
		"cmp .env $HOME/.cache/built-env && echo same": "same",
		"cat node_modules/link conf/local.key":         "dep\nsaved",
		"stat -c %u node_modules/pkg/index.js":         "2000001000",
		"stat -c %h node_modules/pkg/twin.js":          "2",
		"stat -c %Y node_modules/pkg":                  "1000000000",
		"stat -c %u .git/moor-kept conf":               DefaultBoxUID + "\n" + DefaultBoxUID,
		"ls notes.txt 2>/dev/null | wc -l":             "0",
		"git status --porcelain":                       "",
	})
	inTree(t, box, "rm .env")
	if out := r.setup(t, "k1", "cat target/made"); out != told+"\nsaved" {
		t.Errorf("a second call gave %q, want the same", out)
	}
	holds(t, box, map[string]string{"ls .env 2>/dev/null | wc -l": "0"})
}

func pullKeepsItsOwn(t *testing.T, r keptRig) {
	box := r.box(t, "k2", r.src.pull)
	_, err := r.d.SetupIn(context.Background(), "k2", domain.MainBox, "shop", "echo broke; exit 3", nil)
	told := "moor: put back from setup at " + r.src.main + ", as this checkout had none: .env, lib/cache, node_modules, target/made\nbroke"
	if err == nil || err.Error() != told {
		t.Errorf("a failed setup gave %v, want %q", err, told)
	}
	holds(t, box, map[string]string{
		"cat target/keep settings.local target/made":  "pullpullsaved",
		"git status --porcelain --untracked-files=no": "",
		"readlink conf out .npmrc":                    "../outside\n/workspace/outside\n../outside/planted",
		"ls -A /workspace/outside | wc -l":            "0",
	})
}

func putBackAfterACut(t *testing.T, r keptRig) {
	box := r.box(t, "k3", r.src.main)
	inTree(t, box, `mkdir -p .git/moor-kept.new/node_modules && echo half > .git/moor-kept.new/node_modules/half
echo moved > .env && printf './.env\0./node_modules\0' > .git/moor-kept.plan`)
	if out := r.setup(t, "k3", "true"); !strings.Contains(out, ": .env, .npmrc, conf/local.key, lib/cache, node_modules, out, settings.local, target") {
		t.Errorf("setup gave %q, want the file the first run moved named too", out)
	}
	holds(t, box, map[string]string{"cat .env": "moved", "ls node_modules": "link\npkg", "ls -d .git/moor-kept*": ".git/moor-kept"})
}

func writesStayInTheirBox(t *testing.T, r keptRig) {
	first := r.box(t, "k4", r.src.main)
	r.setup(t, "k4", "true")
	inTree(t, first, "echo mine >>target/made && echo mine >>out/made && rm -r node_modules/pkg")
	later := r.box(t, "k5", r.src.main)
	r.setup(t, "k5", "true")
	holds(t, later, map[string]string{"cat target/made out/made node_modules/pkg/index.js": "saved\nsaved\ndep"})
	holds(t, first, map[string]string{"cat target/made": "saved\nmine"})
}

func keepsNoSecret(t *testing.T, r keptRig) {
	script := `ls -A /home/rootless/.ssh /tmp; grep -rlE 'http://x:[^@]+@|PRIVATE KEY-----$' /home/rootless /tmp /golden/moor-kept || true
find /golden/moor-kept -name 'moor-setup*'`
	out, err := exec.Command("docker", "run", "--rm", "--network", "none", "--user", "root", "-v", r.ws.Volume+":/golden:ro", "--entrypoint", "sh", r.ws.Image, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, secret := range []string{"hostkey", "session-env", "maven-settings", "authorized_keys", "moor-setup", "moor-kept"} {
		if strings.Contains(string(out), secret) {
			t.Errorf("the saved state holds %s:\n%s", secret, out)
		}
	}
}
