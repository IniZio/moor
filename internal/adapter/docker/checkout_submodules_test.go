package docker

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// refusingForge serves the repositories under root over HTTP as git does, and answers a fetch of a repository of an
// owner in leftOut as the Box proxy answers one the task's read set left out: 403 forge_not_granted, marked. An owner
// in refused gets the proxy's 403 for any other repository off the read set, with no mark.
func refusingForge(t *testing.T, root string, leftOut, refused []string) string {
	t.Helper()
	backend := filepath.Join(sh(t, "git", "--exec-path"), "git-http-backend")
	git := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, InheritEnv: []string{"PATH"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch {
		case slices.Contains(leftOut, owner):
			w.Header().Set(domain.LeftOutHeader, "public submodule")
			fallthrough
		case slices.Contains(refused, owner):
			w.Header().Set("X-Deny-Reason", string(domain.DenyForge))
			http.Error(w, "not granted. "+domain.LeftOutHeader+": in the body, which marks nothing", http.StatusForbidden)
		default:
			git.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// eoniqShaped serves example-org/app, whose .gitmodules names its organisation's calibration by a relative url and two
// repositories of other owners by https urls, protobuf-c/protobuf-c and ThrowTheSwitch/Unity.git, as oursky/eoniq does.
func eoniqShaped(t *testing.T, leftOut, refused []string) (url, host string) {
	t.Helper()
	return servedApp(t, leftOut, refused, func(host string) string {
		return "[submodule \"calibration\"]\n\tpath = calibration\n\turl = ../calibration.git\n" +
			"[submodule \"protobuf-c\"]\n\tpath = external/protobuf-c\n\turl = http://" + host + "/protobuf-c/protobuf-c\n" +
			"[submodule \"unity\"]\n\tpath = external/unity\n\turl = http://" + host + "/ThrowTheSwitch/Unity.git\n"
	}, "calibration", "external/protobuf-c", "external/unity")
}

// servedApp serves example-org/app, whose .gitmodules is modules of the forge's host and whose gitlinks at paths all
// name example-org/calibration's commit.
func servedApp(t *testing.T, leftOut, refused []string, modules func(host string) string, paths ...string) (url, host string) {
	t.Helper()
	dir := t.TempDir()
	host = refusingForge(t, filepath.Join(dir, "src"), leftOut, refused)
	seed := func(name string, files map[string]string, links ...string) string {
		work := filepath.Join(dir, "work", name)
		git := func(args ...string) string {
			return sh(t, "git", append([]string{"-C", work, "-c", "user.email=seed@example.org", "-c", "user.name=seed"}, args...)...)
		}
		sh(t, "git", "init", "-q", "-b", "main", work)
		for f, text := range files {
			writeFile(t, filepath.Join(work, f), text)
			git("add", f)
		}
		for i := 0; i+1 < len(links); i += 2 {
			git("update-index", "--add", "--cacheinfo", "160000,"+links[i+1]+","+links[i])
		}
		git("commit", "-qm", "seed")
		sh(t, "git", "clone", "-q", "--bare", work, filepath.Join(dir, "src", "example-org", name+".git"))
		return git("rev-parse", "HEAD")
	}
	cal := seed("calibration", map[string]string{"cal.txt": "calibrated\n"})
	var links []string
	for _, p := range paths {
		links = append(links, p, cal)
	}
	seed("app", map[string]string{".gitmodules": modules(host)}, links...)
	return "http://" + host + "/example-org/app.git", host
}

// runCheckoutScript runs the checkout script on this host, with no proxy, in a work tree and scratch directory of its
// own in place of /workspace and /tmp.
func runCheckoutScript(t *testing.T, url, host string) (ws, out string, err error) {
	t.Helper()
	return runCheckoutScriptIn(t, url, host, os.Getenv("PATH"))
}

// runCheckoutScriptIn is runCheckoutScript with path as PATH.
func runCheckoutScriptIn(t *testing.T, url, host, path string) (ws, out string, err error) {
	t.Helper()
	ws, tmp := t.TempDir(), t.TempDir()
	script := strings.ReplaceAll(strings.ReplaceAll(checkoutScript, "/tmp/", tmp+"/"), "/workspace", ws)
	cmd := exec.Command("sh", "-c", script, "sh", url, host, "", "", "", "0", "")
	cmd.Env = []string{"PATH=" + path, "HOME=" + tmp, "HTTP_PROXY=", "HTTPS_PROXY=", "NO_PROXY=", "SSL_CERT_FILE="}
	b, err := cmd.CombinedOutput()
	return ws, string(b), err
}

func TestACheckoutLeavesOutSubmodulesTheReadSetLeftOutAndSaysSo(t *testing.T) {
	t.Parallel()
	url, host := eoniqShaped(t, []string{"protobuf-c", "ThrowTheSwitch"}, nil)
	ws, out, err := runCheckoutScript(t, url, host)
	if err != nil {
		t.Fatalf("checkout failed: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(filepath.Join(ws, "calibration", "cal.txt")); err != nil || string(b) != "calibrated\n" {
		t.Errorf("the granted submodule is not checked out: %q, %v", b, err)
	}
	for _, p := range []string{"external/protobuf-c", "external/unity"} {
		if got, err := os.ReadDir(filepath.Join(ws, p)); err != nil || len(got) != 0 {
			t.Errorf("%s holds %d entries (%v), want an empty directory", p, len(got), err)
		}
	}
	if want := "main at "; !strings.Contains(out, want) || !strings.Contains(out, "left out protobuf-c/protobuf-c, ThrowTheSwitch/Unity (not covered by the access of this task)") {
		t.Errorf("checkout said %q, want what it checked out and the two submodules it left out", out)
	}
}

func TestACheckoutStillFailsOnASubmoduleTheProxyRefusesUnmarked(t *testing.T) {
	t.Parallel()
	url, host := eoniqShaped(t, []string{"protobuf-c"}, []string{"ThrowTheSwitch"})
	if _, out, err := runCheckoutScript(t, url, host); err == nil || !strings.Contains(out, "ThrowTheSwitch/Unity.git' into submodule path") {
		t.Fatalf("checkout gave %v over a submodule the proxy refused unmarked, want it failed there: %s", err, out)
	}
}
