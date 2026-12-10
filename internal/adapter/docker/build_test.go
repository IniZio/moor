package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// fixtureSetup fills the cache, as a package install does, and the inner Docker, as a compose pull does, offline.
const fixtureSetup = `set -e
mkdir -p "$HOME/.cache" && echo built > "$HOME/.cache/warm-tool"
tar -cf - -C /etc hostname | docker import - warmfixture:1
`

// gitSource serves a fixture repository with git http-backend at the Docker bridge's gateway, which a Box egress
// proxy reaches, and gives a patch that makes its setup write one more file.
func gitSource(t *testing.T) (url, host, head, patch string) {
	t.Helper()
	dir := t.TempDir()
	work, bare := filepath.Join(dir, "work"), filepath.Join(dir, "src", "fixture.git")
	git := func(args ...string) string {
		return sh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
	}
	sh(t, "git", "init", "-q", "-b", "main", work)
	writeFile(t, filepath.Join(work, "setup.sh"), fixtureSetup)
	git("add", "setup.sh")
	git("commit", "-qm", "seed")
	sh(t, "git", "clone", "-q", "--bare", work, bare)
	writeFile(t, filepath.Join(work, "setup.sh"), fixtureSetup+"echo patched > \"$HOME/.cache/warm-patched\"\n")
	patch = git("diff") + "\n"
	host = serveGit(t, filepath.Join(dir, "src"))
	return "http://" + host + "/fixture.git", host, git("rev-parse", "HEAD"), patch
}

// serveGit serves root as a forge that ignores a clone's filter, which git answers with the whole history.
func serveGit(t *testing.T, root string) string {
	t.Helper()
	return serveGitEnv(t, root)
}

// serveGitEnv is serveGit with more git settings, given as environment variables.
func serveGitEnv(t *testing.T, root string, env ...string) string {
	t.Helper()
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(sh(t, "git", "--exec-path"), "git-http-backend")
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: &cgi.Handler{
		Path: backend, Env: append([]string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, env...), InheritEnv: []string{"PATH"},
	}}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func submoduleSource(t *testing.T, subURL func(host string) string) (url, host, head string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "src", "example-org")
	host = serveGit(t, filepath.Join(dir, "src"))
	seed := func(name string, files map[string]string, extra ...string) string {
		work := filepath.Join(dir, name)
		git := func(args ...string) string {
			return sh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
		}
		sh(t, "git", "init", "-q", "-b", "main", work)
		for f, text := range files {
			writeFile(t, filepath.Join(work, f), text)
			git("add", f)
		}
		if len(extra) > 0 {
			git("update-index", "--add", "--cacheinfo", "160000,"+extra[0]+",lib")
		}
		git("commit", "-qm", "seed")
		sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(root, name+".git"))
		return git("rev-parse", "HEAD")
	}
	lib := seed("lib", map[string]string{"lib.txt": "from the submodule\n"})
	gitmodules := "[submodule \"lib\"]\n\tpath = lib\n\turl = " + subURL(host) + "\n"
	head = seed("app", map[string]string{".gitmodules": gitmodules}, lib)
	return "http://" + host + "/example-org/app.git", host, head
}

func TestAWarmBuildChecksOutASubmoduleNamedByAnSSHURL(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	url, host, head := submoduleSource(t, func(host string) string { return "git@" + host + ":example-org/lib.git" })
	portal, _ := fakePortal(t, host)
	dropWarm(t, d, "sub")
	b := WarmBuild{Key: "sub", Task: "wbs", Checkout: Checkout{URL: url, Host: host, Commit: head}, Setup: "grep -q 'from the submodule' lib/lib.txt", Portal: portal, BoxToken: "box.t"}
	if ws, err := d.BuildWarm(context.Background(), b); err != nil || ws.Commit != head {
		t.Fatalf("a build of a repository with an SSH submodule gave %+v, %v", ws, err)
	}
}

func TestACheckoutRefusesAnSSHURLTheRewriteMissesAtOnceAndNamesIt(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	const other = "ssh://git@192.0.2.1/example-org/lib.git"
	url, host, head := submoduleSource(t, func(string) string { return other })
	portal, _ := fakePortal(t, host)
	dropWarm(t, d, "subssh")
	b := WarmBuild{Key: "subssh", Task: "wbx", Checkout: Checkout{URL: url, Host: host, Commit: head}, Portal: portal, BoxToken: "box.t"}
	ctx := context.Background()
	_, volume := d.warmNames(b.Key)
	bd := d.builder()
	t.Cleanup(func() {
		_, _ = bd.clear(context.WithoutCancel(ctx))
		_, _ = d.run(context.WithoutCancel(ctx), "volume", "rm", "-f", volume)
	})
	if _, err := d.run(ctx, "volume", "create", volume); err != nil {
		t.Fatal(err)
	}
	if err := bd.Up(ctx, Spec{Key: Key{Task: b.Task, Run: 1, Gen: 1}, Portal: b.Portal, BoxToken: b.BoxToken, golden: volume}); err != nil {
		t.Fatalf("start the build Box: %v", err)
	}
	began := time.Now()
	_, err = bd.Checkout(ctx, b.Task, domain.MainBox, b.Checkout)
	took := time.Since(began)
	if err == nil || !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), "transport 'ssh' not allowed") {
		t.Fatalf("a submodule at %s gave %v, want the SSH transport refused and the URL named", other, err)
	}
	if took > 5*time.Second {
		t.Errorf("the refused SSH clone took %s, want it refused at once: %v", took.Round(time.Second), err)
	}
	t.Logf("refused in %s: %v", took.Round(100*time.Millisecond), err)
}

func dropWarm(t *testing.T, d *Docker, key string) {
	image, volume := d.warmNames(key)
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "rmi", image).CombinedOutput()
		_, _ = exec.Command("docker", "volume", "rm", volume).CombinedOutput()
	})
}

func label(t *testing.T, kind, name, key string) string {
	t.Helper()
	format := "{{index .Config.Labels \"" + key + "\"}}"
	if kind == "volume" {
		format = "{{index .Labels \"" + key + "\"}}"
	}
	return sh(t, "docker", kind, "inspect", "-f", format, name)
}

func TestAWarmBuildKeepsWhatSetupMadeAndAFailedOneKeepsThePreviousState(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	url, host, head, patch := gitSource(t)
	portal, _ := fakePortal(t, host)
	dropWarm(t, d, "k1")
	dropWarm(t, d, "k2")
	b := WarmBuild{
		Key: "k1", Task: "wb1", Checkout: Checkout{URL: url, Host: host, Commit: head}, Setup: "sh setup.sh && id -u >$HOME/.cache/warm-uid",
		Patches: []Patch{{Name: "01-patched.patch", Diff: patch}}, Portal: portal, BoxToken: "box.t",
	}
	began := time.Now()
	ws, err := d.BuildWarm(context.Background(), b)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Logf("warm build in %s", time.Since(began).Round(100*time.Millisecond))
	if ws.Key != "k1" || ws.Commit != head || ws.BuiltAt.IsZero() {
		t.Fatalf("the build reported %+v, want key k1 at %s with its time", ws, head)
	}
	if again, err := d.BuildWarm(context.Background(), b); err != nil || again != ws {
		t.Fatalf("a second build of the same key gave %+v, %v, want the state it has", again, err)
	}
	t.Run("the image and the golden volume carry the key and no checkout", func(t *testing.T) { keptLabelled(t, ws) })
	t.Run("a Box from the warm state has what setup made", func(t *testing.T) { holdsSetup(t, d, portal, ws) })
	t.Run("a failed build keeps the previous state", func(t *testing.T) { failedKeepsPrevious(t, d, b, ws) })
}

func keptLabelled(t *testing.T, ws domain.WarmState) {
	if label(t, "image", ws.Image, labelWarm) != "k1" || label(t, "volume", ws.Volume, labelWarm) != "k1" {
		t.Fatalf("the image and the golden volume are not labelled with the key")
	}
	if out, err := exec.Command("docker", "run", "--rm", "--entrypoint", "sh", ws.Image, "-c", "test ! -e /workspace/setup.sh").CombinedOutput(); err != nil {
		t.Fatalf("the warm image holds the checkout: %v: %s", err, out)
	}
	config := sh(t, "docker", "image", "inspect", "-f", "{{json .Config.Env}} {{json .Config.Labels}}", ws.Image)
	for _, secret := range []string{"http://x:", "box.t"} {
		if strings.Contains(config, secret) {
			t.Errorf("the warm image's environment or labels carry %q: %s", secret, config)
		}
	}
	if !strings.Contains(config, `"HTTPS_PROXY="`) {
		t.Errorf("the warm image's proxy variable is not emptied: %s", config)
	}
}

func holdsSetup(t *testing.T, d *Docker, portal string, ws domain.WarmState) {
	box := upWarm(t, d, portal, "w1", ws)
	for file, want := range map[string]string{"warm-tool": "built", "warm-patched": "patched", "warm-uid": "0"} {
		if got := sh(t, "docker", "exec", box, "cat", "/home/rootless/.cache/"+file); got != want {
			t.Errorf("a Box from the warm state reads %q from %s, want %q", got, file, want)
		}
	}
	if got, err := innerImages(box); err != nil || got != "warmfixture:1" {
		t.Errorf("the inner Docker of a Box from the warm state lists %q, %v, want the image setup imported", got, err)
	}
	if nat := sh(t, "docker", "exec", box, "sh", "-c", `nsenter -U -n --preserve-credentials -t "$(cat /run/user/$(id -u)/docker.pid)" iptables -t nat -S PREROUTING`); !strings.Contains(nat, "198.18.0.1") {
		t.Errorf("a Box from the warm state was ready before its nested containers' redirect:\n%s", nat)
	}
}

func failedKeepsPrevious(t *testing.T, d *Docker, b WarmBuild, ws domain.WarmState) {
	imageID, golden := sh(t, "docker", "image", "inspect", "-f", "{{.Id}}", ws.Image), goldenSum(t, ws.Volume)
	b.Key, b.Setup = "k2", "sh setup.sh && echo the setup broke >&2 && exit 7"
	if _, err := d.BuildWarm(context.Background(), b); err == nil || !strings.Contains(err.Error(), "the setup broke") {
		t.Fatalf("a failing build gave %v, want the setup's last lines", err)
	}
	image, volume := d.warmNames("k2")
	if exec.Command("docker", "image", "inspect", image).Run() == nil || exec.Command("docker", "volume", "inspect", volume).Run() == nil {
		t.Errorf("a failed build left its image or golden volume")
	}
	if sh(t, "docker", "image", "inspect", "-f", "{{.Id}}", ws.Image) != imageID || goldenSum(t, ws.Volume) != golden {
		t.Errorf("a failed build changed the previous warm state")
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
