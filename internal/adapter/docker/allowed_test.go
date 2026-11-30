package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

func readPortal(t *testing.T, host string, allowed ...string) string {
	t.Helper()
	list := []any{map[string]any{"host": "github.com", "path": "example-org/app"}}
	for _, a := range allowed {
		list = append(list, map[string]any{"host": "github.com", "path": a})
	}
	git := map[string]any{"name": "git", "hosts": []string{host}, "allow": []string{
		"GET /{repo}.git/info/refs", "POST /{repo}.git/git-upload-pack", "GET /{allowed}.git/info/refs", "POST /{allowed}.git/git-upload-pack",
	}}
	portal, _ := portalWith(t, map[string]any{
		"version": 1, "repo": map[string]any{"host": "github.com", "path": "example-org/app"}, "allowed": list,
		"rules": append(registry(boxAllow...), git),
	})
	return portal
}

func TestAWarmBuildFetchesASubmoduleOnlyWhenItIsOnTheAllowedList(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	url, host, head := submoduleSource(t, func(string) string { return "../lib.git" })
	dropWarm(t, d, "listed")
	listed := WarmBuild{
		Key: "listed", Task: "wbl", Checkout: Checkout{URL: url, Host: host, Commit: head}, Setup: "grep -q 'from the submodule' lib/lib.txt",
		Portal: readPortal(t, host, "example-org/lib"), BoxToken: "box.t",
	}
	if ws, err := d.BuildWarm(context.Background(), listed); err != nil || ws.Commit != head {
		t.Fatalf("a build whose submodule is on the list gave %+v, %v", ws, err)
	}
	dropWarm(t, d, "unlisted")
	unlisted := WarmBuild{Key: "unlisted", Task: "wbu", Checkout: Checkout{URL: url, Host: host, Commit: head}, Portal: readPortal(t, host), BoxToken: "box.t"}
	_, err = d.BuildWarm(context.Background(), unlisted)
	if want := "example-org/lib is not on the allowed list. Add it under repositories in Settings to let tasks fetch it."; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a build whose submodule is off the list gave %v, want it to say %q", err, want)
	}
	t.Logf("the build failed with: %v", err)
}

// askingForge answers 401 for lib, as a forge does for a private repository fetched without a credential.
func askingForge(t *testing.T, host string) string {
	t.Helper()
	gw := sh(t, "docker", "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}")
	ln, err := net.Listen("tcp", net.JoinHostPort(gw, "0"))
	if err != nil {
		t.Fatal(err)
	}
	git := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: host})
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/lib.git/") {
			git.ServeHTTP(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func TestASubmoduleOffTheListFailsTheBuildAtOnceWithOneLineSayingWhatToAdd(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	_, origin, head := submoduleSource(t, func(string) string { return "../lib.git" })
	host := askingForge(t, origin)
	git := map[string]any{"name": "github-git", "hosts": []string{host}, "allow": []string{"GET|POST /{repo}.git/**"}}
	downloads := map[string]any{"name": "downloads", "hosts": []string{host}, "allow": []string{"GET /**"}}
	portal, _ := portalWith(t, map[string]any{
		"version": 1, "repo": map[string]any{"host": "github.com", "path": "example-org/app"},
		"allowed": []any{map[string]any{"host": "github.com", "path": "example-org/app"}},
		"rules":   append(registry(boxAllow...), git, downloads),
	})
	dropWarm(t, d, "asked")
	b := WarmBuild{Key: "asked", Task: "wba", Checkout: Checkout{URL: "http://" + host + "/example-org/app.git", Host: host, Commit: head}, Portal: portal, BoxToken: "box.t"}
	_, err = d.BuildWarm(context.Background(), b)
	if err == nil {
		t.Fatal("a build whose submodule the forge refuses passed")
	}
	reason, output, _ := strings.Cut(err.Error(), "\n")
	if want := "check out: submodule lib: example-org/lib is not on the allowed list. Add it under repositories in Settings to let tasks fetch it."; reason != want {
		t.Errorf("the reason is %q, want %q", reason, want)
	}
	if strings.Contains(output, "terminal prompts disabled") || strings.Count(output, "fatal: clone of") != 1 {
		t.Errorf("git's output after the reason is %q, want one attempt and no credential prompt", output)
	}
	t.Logf("the build failed with: %v", err)
}
