package docker

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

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
	if owner := sh(t, "docker", "exec", box, "stat", "-c", "%u", "/workspace/ran.txt"); owner != BoxUID {
		t.Fatalf("the setup ran as user %s in /workspace, want the Box user %s", owner, BoxUID)
	}
	sh(t, "docker", "exec", "-u", BoxUID, box, "rm", "/workspace/ran.txt")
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
	defer sh(t, "docker", "exec", "-u", BoxUID, box, "rm", "-f", "/workspace/setup.env")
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
