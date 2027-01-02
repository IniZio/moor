package docker

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func setupLines(t *testing.T, d *Docker, task domain.TaskID) {
	t.Run("the setup line runs once and keeps the tail of its output", func(t *testing.T) { setupRuns(t, d, task) })
	t.Run("a setup line that failed is not run again in the Box", func(t *testing.T) { setupFailsOnce(t, d, task) })
	t.Run("a setup line gets the environment of an agent session", func(t *testing.T) { setupSessionEnv(t, d, task) })
	t.Run("every place a command runs has the certificate variables", func(t *testing.T) { trustedPlaces(t, d, task) })
	t.Run("a setup line runs as the user of an agent session", func(t *testing.T) { setupSessionUser(t, d, task) })
	t.Run("a Box exec runs as the user of an agent session and stops when killed", func(t *testing.T) { execSessionUser(t, d, task) })
	t.Run("a setup line still running is joined, told as it runs, and never started twice", func(t *testing.T) { setupJoined(t, d, task) })
}

// setupRuns shows a setup line that fails gives its output tail and leaves the next run to start afresh, one that
// works runs in the work tree through the proxy settings and keeps only the last 20 lines of its output, and a repeat
// of it changes nothing and says the same.
func setupRuns(t *testing.T, d *Docker, task domain.TaskID) {
	ctx := context.Background()
	box := d.name(task, string(Box))
	if _, err := d.Setup(ctx, task, domain.MainBox, "echo building; echo boom >&2; exit 3"); err == nil || !strings.Contains(err.Error(), "building") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("a failing setup gave %v, want its output tail as the reason", err)
	}
	sh(t, "docker", "exec", box, "sh", "-c", "test ! -e /workspace/.git/moor-setup")

	var want []string
	for i := 12; i <= 31; i++ {
		want = append(want, strconv.Itoa(i))
	}
	got, err := d.Setup(ctx, task, domain.MainBox, `test -n "$https_proxy" && touch ran.txt && seq 1 31`)
	if err != nil || got != strings.Join(want, "\n") {
		t.Fatalf("setup gave %q, %v, want the last 20 lines", got, err)
	}
	if owner := sh(t, "docker", "exec", box, "stat", "-c", "%u", "/workspace/ran.txt"); owner != DefaultBoxUID {
		t.Fatalf("the setup ran as user %s in /workspace, want the Box user %s", owner, DefaultBoxUID)
	}
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "rm", "/workspace/ran.txt")
	again, err := d.Setup(ctx, task, domain.MainBox, "exit 9")
	if err != nil || again != got {
		t.Fatalf("a repeated setup gave %q, %v, want %q and no run", again, err, got)
	}
	sh(t, "docker", "exec", box, "sh", "-c", "test ! -e /workspace/ran.txt")
}

// specEnv is a variable the settings set in the Box, its value quoted as a shell must quote it.
var specEnv = []domain.EnvVar{{Name: "MOOR_SETTING", Value: "a b'c"}}

// sessionOnly are the variables sshd and bash set for each shell process on their own.
var sessionOnly = []string{"PWD", "OLDPWD", "SHLVL", "_", "SSH_CLIENT", "SSH_CONNECTION", "SSH_ORIGINAL_COMMAND", "USER", "LOGNAME", "MAIL", "SHELL", "MOTD_SHOWN"}

// setupSessionEnv shows a setup line runs with every variable an agent's shell session has, with the same value, so a
// command that works for the agent works in setup.
func setupSessionEnv(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	resetSetup(t, box)
	defer resetSetup(t, box)
	defer sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "rm", "-f", "/workspace/setup.env")
	out, err := inBox(d, task, "printenv")
	if err != nil {
		t.Fatalf("printenv in a session: %v: %s", err, out)
	}
	session := envMap(out)
	for _, n := range []string{"NODE_USE_ENV_PROXY", "npm_config_store_dir", "UV_CACHE_DIR", "MOOR_SETTING"} {
		if session[n] == "" {
			t.Fatalf("a session has no %s, want it set: %v", n, session)
		}
	}
	if _, err := d.Setup(context.Background(), task, domain.MainBox, "printenv >setup.env"); err != nil {
		t.Fatal(err)
	}
	setup := envMap(sh(t, "docker", "exec", box, "cat", "/workspace/setup.env"))
	for n, v := range session {
		if !slices.Contains(sessionOnly, n) && setup[n] != v {
			t.Errorf("the setup line has %s=%q, a session %q", n, setup[n], v)
		}
	}
}

// setupSessionUser shows a setup line runs as the user of an agent session, so a build that passes that user's id to
// a Dockerfile, for useradd and chown, works in setup as it works for the agent.
func setupSessionUser(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	resetSetup(t, box)
	defer resetSetup(t, box)
	if _, err := d.Setup(context.Background(), task, domain.MainBox, idsTo("setup.id")); err != nil {
		t.Fatal(err)
	}
	sameUser(t, d, task, "setup.id")
}

// execSessionUser shows a Box exec runs as the user of an agent session, and a kill still stops it.
func execSessionUser(t *testing.T, d *Docker, task domain.TaskID) {
	ctx := context.Background()
	if n, err := d.StartExec(ctx, task, domain.MainBox, "", idsTo("exec.id"), ""); err != nil || execEnd(t, d, task, n).Code != 0 {
		t.Fatalf("exec %d: %v", n, err)
	}
	sameUser(t, d, task, "exec.id")
	n, err := d.StartExec(ctx, task, domain.MainBox, "", "sleep 300", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SignalExec(ctx, task, domain.MainBox, n, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if look := execEnd(t, d, task, n); look.Code != 137 {
		t.Fatalf("a killed exec ended %+v, want code 137", look)
	}
}

func execEnd(t *testing.T, d *Docker, task domain.TaskID, n int) ExecLook {
	t.Helper()
	for range 100 {
		look, err := d.LookExec(context.Background(), task, domain.MainBox, n)
		if err != nil || look.State != domain.ExecRunning {
			if err != nil || look.State != domain.ExecEnded {
				t.Fatalf("exec %d: %+v, %v, want it ended", n, look, err)
			}
			return look
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("exec %d still runs", n)
	return ExecLook{}
}

// idsTo is a command that writes the user and group it runs as, then the owner of the file it made, to /workspace/name.
func idsTo(name string) string {
	return "cd /workspace && id -u >" + name + " && id -g >>" + name + " && stat -c %u:%g " + name + " >>" + name
}

// sameUser shows the ids in /workspace/name are those an agent session runs as, root in the Box's user namespace.
func sameUser(t *testing.T, d *Docker, task domain.TaskID, name string) {
	t.Helper()
	defer sh(t, "docker", "exec", "-u", DefaultBoxUID, d.name(task, string(Box)), "rm", "-f", "/workspace/"+name, "/workspace/agent.id")
	agent, err := inBox(d, task, idsTo("agent.id")+" && cat agent.id")
	if err != nil || agent != "0\n0\n0:0" {
		t.Fatalf("an agent session wrote %q, %v, want root's ids", agent, err)
	}
	if got := sh(t, "docker", "exec", "-u", DefaultBoxUID, d.name(task, string(Box)), "cat", "/workspace/"+name); got != agent {
		t.Errorf("%s has %q, an agent session %q", name, got, agent)
	}
}

func envMap(s string) map[string]string {
	m := map[string]string{}
	for l := range strings.Lines(s) {
		if n, v, ok := strings.Cut(strings.TrimSuffix(l, "\n"), "="); ok {
			m[n] = v
		}
	}
	return m
}

// setupFailsOnce shows a line that failed in a Box is not run again there: all Setup knows lives in the Box, so a
// second call is what a runner that restarted sends.
func setupFailsOnce(t *testing.T, d *Docker, task domain.TaskID) {
	box := d.name(task, string(Box))
	resetSetup(t, box)
	defer resetSetup(t, box)
	for i := range 2 {
		if _, err := d.Setup(context.Background(), task, domain.MainBox, "echo ran >>count.txt; echo nope >&2; exit 4"); err == nil || !strings.Contains(err.Error(), "nope") {
			t.Fatalf("call %d gave %v, want the failure with its tail", i, err)
		}
	}
	if runs := sh(t, "docker", "exec", box, "cat", "/workspace/count.txt"); runs != "ran" {
		t.Fatalf("the failed line ran %q, want once", runs)
	}
}
