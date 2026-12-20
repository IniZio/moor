//go:build browser

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const anywhereRun = `name: anywhere
on:
  workflow_dispatch:
prompt: Look around
`

const reviewRun = `name: review
on:
  pull_request:
    types: [opened]
prompt: Review ${{ event.pull_request.html_url }}.
`

// countPosts counts the POST requests htmx sends from the page, in window.posts.
const countPosts = `(() => { window.posts = 0; document.addEventListener("htmx:beforeRequest", (e) => { if (e.detail.requestConfig.verb === "post") window.posts++; }); })()`

// Enter in the Run menu's repository search sends nothing: picking a repository and pressing Start are the person's own
// clicks. Enter in a pull request link presses Start, once.
func TestEnterInTheRunMenuStartsARunOnlyFromAPullRequestLink(t *testing.T) {
	dir := t.TempDir()
	args := []string{}
	for i := range 8 {
		args = append(args, "-installed", fmt.Sprintf("example-org/svc-%02d", i))
	}
	fakeURL, keyFile := fakeGitHub(t, dir, args...)
	home := filepath.Join(dir, "home")
	must(t, os.MkdirAll(filepath.Join(home, "tasks"), 0o755))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "anywhere.yaml"), []byte(anywhereRun), 0o644))
	must(t, os.WriteFile(filepath.Join(home, "tasks", "review.yaml"), []byte(reviewRun), 0o644))
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: freeAddr(t), dsn: pgtest.SchemaDSN(t), env: []string{"PORTAL_HOME_DIR=" + home}}
	pt.start(t)
	pt.saveSettings(t, modelDoc+appCredentials(fakeURL), appSecrets(t, keyFile))
	session := "runenter-" + randHex(t, 4)
	ab := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("agent-browser", append([]string{"--session", session}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("agent-browser %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { _, _ = runCmd("agent-browser", "--session", session, "close") })
	ab("set", "viewport", "1280", "800")
	ab("--headers", `{"`+userHeader+`":"Mia"}`, "open", "http://"+pt.addr+"/saved/anywhere")
	ab("click", "#runmenu > summary")
	ab("click", "#runmenu #rpick > button")
	ab("wait", "#runmenu input[aria-label='Search repositories']")
	ab("eval", countPosts)
	ab("fill", "#runmenu input[aria-label='Search repositories']", "svc-0")
	time.Sleep(time.Second)
	ab("click", "#runmenu input[aria-label='Search repositories']")
	ab("press", "Enter")
	time.Sleep(2 * time.Second)
	if posts := ab("eval", "window.posts"); posts != "0" {
		t.Errorf("Enter in the Run menu search sent %s POST requests, want none", posts)
	}

	ab("open", "http://"+pt.addr+"/saved/review")
	ab("click", "#runmenu > summary")
	ab("eval", countPosts)
	ab("fill", "#runinput", "https://github.com/example-org/svc-00/pull/1")
	ab("press", "Enter")
	time.Sleep(2 * time.Second)
	if posts := ab("eval", "window.posts"); posts != "1" {
		t.Errorf("Enter in the pull request link sent %s POST requests, want 1", posts)
	}
}
