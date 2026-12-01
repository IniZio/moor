package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/wire"
)

func runBox(t *testing.T, base string, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	calm := quick
	calm.tick = time.Hour
	code := run(args, envFor(base), &out, &errw, calm)
	return code, out.String(), errw.String()
}

func TestANamedStartAsksForThatBoxAndSaysWhenItIsReady(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Name: "web", Box: wire.BoxStarted, Reach: "rootless@t-box-web", Tree: "/workspace"}))
	code, out, errw := runBox(t, srv.URL, "start", "web")
	if code != 0 || errw != "" || !regexp.MustCompile(`^web ready in \d+\.\ds, /workspace\n$`).MatchString(out) {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errw)
	}
	if c.paths[0] != "POST /internal/tasks/7/boxes/web" || c.auth[0] != "Bearer task.secret" {
		t.Errorf("the call was %v %v", c.paths, c.auth)
	}
}

func TestFreshIsSentAsAQueryInEitherOrder(t *testing.T) {
	for _, args := range [][]string{{"start", "web", "--fresh"}, {"start", "--fresh", "web"}} {
		var got string
		srv, _ := portal(t, func(_ int, w http.ResponseWriter, r *http.Request) {
			got = r.Method + " " + r.URL.RequestURI()
			_ = json.NewEncoder(w).Encode(wire.BoxAnswer{Box: wire.BoxStarted})
		})
		if code, _, errw := runBox(t, srv.URL, args...); code != 0 || got != "POST /internal/tasks/7/boxes/web?fresh=1" {
			t.Errorf("%v: exit %d, call %q, stderr %q", args, code, got, errw)
		}
	}
}

func TestANamedBoxThatAlreadyRunsIsSaidSo(t *testing.T) {
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning, Tree: "/workspace"}))
	if code, out, _ := runBox(t, srv.URL, "start", "api"); code != 0 || out != "api already running, /workspace\n" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestBareStartStaysTheMainBoxAndSaysNothing(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxStarted}))
	if code, out, errw := runBox(t, srv.URL, "start"); code != 0 || out != "" || errw != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errw)
	}
	if c.paths[0] != "POST /internal/tasks/7/box" {
		t.Errorf("the call was %v", c.paths)
	}
}

func TestAMainBoxNamedOutrightIsAskedForByItsName(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning, Tree: "/workspace"}))
	if code, _, errw := runBox(t, srv.URL, "start", "main"); code != 0 || c.paths[0] != "POST /internal/tasks/7/boxes/main" {
		t.Errorf("exit %d, calls %v, stderr %q", code, c.paths, errw)
	}
}

func TestABadNameIsRefusedBeforeAnythingIsSent(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning}))
	for _, args := range [][]string{
		{"start", "Web"},
		{"start", "desk"},
		{"start", "a/b"},
		{"start", "web", "extra"},
		{"start", "--fresh"},
		{"start", "web", "--bogus"},
		{"stop"},
		{"stop", "relay"},
		{"stop", "a", "b"},
		{"exec"},
		{"exec", "Bad", "--", "ls"},
		{"port"},
		{"port", "api"},
		{"port", "api", "http"},
		{"port", "api", "0"},
		{"port", "api", "70000"},
		{"port", "Bad", "80"},
		{"list", "x"},
	} {
		code, out, errw := runBox(t, srv.URL, args...)
		if code != 2 || out != "" || errw == "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errw)
		}
	}
	if c.count() != 0 {
		t.Errorf("%d calls were sent", c.count())
	}
}

func TestAStartTheLimitRefusesIsExit125WithTheReason(t *testing.T) {
	srv, c := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "this task already has 4 Boxes", http.StatusConflict)
	})
	code, _, errw := runBox(t, srv.URL, "start", "cache")
	if code != 125 || c.count() != 1 || !strings.Contains(errw, "this task already has 4 Boxes") {
		t.Errorf("exit %d, %d calls, stderr %q", code, c.count(), errw)
	}
}

func TestAFailedNamedSetupIsExit125WithItsLines(t *testing.T) {
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxStarted, SetupFailed: "npm ci\nENOENT"}))
	if code, out, errw := runBox(t, srv.URL, "start", "web"); code != 125 || out != "" || !strings.Contains(errw, "ENOENT") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errw)
	}
}

func TestStopDeletesThatBox(t *testing.T) {
	srv, c := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	code, out, errw := runBox(t, srv.URL, "stop", "api")
	if code != 0 || out != "api stopped\n" || errw != "" || c.paths[0] != "DELETE /internal/tasks/7/boxes/api" || c.auth[0] != "Bearer task.secret" {
		t.Errorf("exit %d, stdout %q, stderr %q, calls %v %v", code, out, errw, c.paths, c.auth)
	}
}

func TestAStopThePortalRefusesSaysWhy(t *testing.T) {
	srv, _ := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no Box named api", http.StatusNotFound)
	})
	if code, _, errw := runBox(t, srv.URL, "stop", "api"); code != 125 || !strings.Contains(errw, "no Box named api") {
		t.Errorf("exit %d, stderr %q", code, errw)
	}
}

func TestListPrintsNameAndStateOneBoxPerLine(t *testing.T) {
	for name, body := range map[string]string{
		"an array":    `[{"name":"main","state":"ready"},{"name":"api","state":"stopped","detail":"x"}]`,
		"an object":   `{"boxes":[{"name":"main","state":"ready"},{"name":"api","state":"stopped"}]}`,
		"Go's fields": `[{"Name":"main","State":"ready"},{"Name":"api","State":"stopped"}]`,
		"empty main":  `[{"name":"","state":"ready"},{"name":"api","state":"stopped"}]`,
	} {
		srv, c := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
		code, out, _ := runBox(t, srv.URL, "list")
		if code != 0 || out != "main ready\napi stopped\n" || c.paths[0] != "GET /internal/tasks/7/boxes" {
			t.Errorf("%s: exit %d, stdout %q, calls %v", name, code, out, c.paths)
		}
	}
}

func TestListWithNoBoxesPrintsNothing(t *testing.T) {
	srv, _ := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) })
	if code, out, _ := runBox(t, srv.URL, "list"); code != 0 || out != "" {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

func TestPortPrintsTheSiblingURLAndAsksNoOne(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{}))
	code, out, errw := runBox(t, srv.URL, "port", "api", "3000")
	if code != 0 || out != "http://api:3000\n" || !strings.Contains(errw, "publish") || c.count() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, %d calls", code, out, errw, c.count())
	}
}

// fakeSSH stands in for box-ssh: it records its arguments and runs the remote command here, as sshd would there.
func fakeSSH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	tool := filepath.Join(dir, "box-ssh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$1\" > " + rec + "\nshift\nexec /bin/sh -c \"$1\"\n"
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := sshTool
	sshTool = tool
	t.Cleanup(func() { sshTool = old })
	return rec
}

func TestExecAsksThePortalThenRunsTheCommandOnTheReachItGave(t *testing.T) {
	rec := fakeSSH(t)
	tree := t.TempDir()
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning, Reach: "rootless@t-box-web", Tree: tree}))
	var out, errw bytes.Buffer
	code := run([]string{"exec", "web", "--", "sh", "-c", "pwd; printf '%s|' \"a'b c\" x; exit 7"}, envFor(srv.URL), &out, &errw, quick)
	if code != 7 {
		t.Errorf("exit %d, want the command's 7; stderr %q", code, errw.String())
	}
	if got := out.String(); got != tree+"\na'b c|x|" {
		t.Errorf("the command printed %q, want its folder %q then its quoted arguments", got, tree)
	}
	if c.paths[0] != "GET /internal/tasks/7/boxes/web" || c.auth[0] != "Bearer task.secret" {
		t.Errorf("the call was %v %v", c.paths, c.auth)
	}
	if b, _ := os.ReadFile(rec); string(b) != "rootless@t-box-web\n" {
		t.Errorf("box-ssh was given target %q", b)
	}
}

func TestExecWithoutATreeRunsInWorkspaceOrWhereItCan(t *testing.T) {
	fakeSSH(t)
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning, Reach: "r@h"}))
	var out, errw bytes.Buffer
	if code := run([]string{"exec", "web", "--", "echo", "ok"}, envFor(srv.URL), &out, &errw, quick); code != 0 || !strings.HasSuffix(out.String(), "ok\n") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errw.String())
	}
}

func TestExecOfAnUnknownBoxSaysWhyAndHowToStartIt(t *testing.T) {
	fakeSSH(t)
	srv, _ := portal(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no Box named web", http.StatusNotFound)
	})
	code, out, errw := runBox(t, srv.URL, "exec", "web", "--", "ls")
	if code != 125 || out != "" || !strings.Contains(errw, "no Box named web") || !strings.Contains(errw, "box start web") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errw)
	}
}

func TestExecWithNoReachIsAFailureNotARunOnTheDesk(t *testing.T) {
	fakeSSH(t)
	srv, _ := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning}))
	if code, out, errw := runBox(t, srv.URL, "exec", "web", "--", "echo", "desk"); code != 125 || out != "" || errw == "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errw)
	}
}

func TestExecNeedsTheDashesAndACommand(t *testing.T) {
	srv, c := portal(t, reply(wire.BoxAnswer{Box: wire.BoxRunning, Reach: "r@h"}))
	for _, args := range [][]string{{"exec", "web"}, {"exec", "web", "--"}, {"exec", "web", "ls"}} {
		if code, _, errw := runBox(t, srv.URL, args...); code != 2 || !strings.Contains(errw, "usage") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errw)
		}
	}
	if c.count() != 0 {
		t.Errorf("%d calls were sent", c.count())
	}
}

func TestTheBoxToolRunsOnTheDeskWhateverTheLineAsksOfTheBox(t *testing.T) {
	for _, line := range []string{
		"box start api", "box start api --fresh", "box stop api", "box list", "box port api 3000",
		"box exec web -- curl -sf http://api:3000/",
		"box exec api -- sh -c 'mkdir -p /tmp/api && echo hi > /tmp/api/index.html'",
		"/usr/local/bin/box list",
		envelope(`'box exec web -- ls'`),
	} {
		got := routeOf(line)
		if len(got.run) == 0 || got.run[0] != "/usr/local/bin/box" {
			t.Errorf("%q runs as %+v, want the box tool on the desk", line, got)
		}
	}
	for _, line := range []string{"boxes list", "./box list", "box list; hostname", "box list | cat", "echo box list", "box exec web -- ls $HOME"} {
		if got := routeOf(line); got.run != nil {
			t.Errorf("%q runs as %+v", line, got)
		}
	}
}
