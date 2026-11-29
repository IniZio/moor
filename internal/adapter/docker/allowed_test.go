package docker

import (
	"context"
	"strings"
	"testing"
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
