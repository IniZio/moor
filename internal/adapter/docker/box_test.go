package docker

import (
	"context"
	"os/user"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// stopStart checks the agent names hosts and the Box resolves the spec's names, then stops the Box of a task that is up,
// finds it listed and stopped with the desk still up, then starts it and finds a file written before the stop,
// /etc/hosts still the agent's and the spec's names written again.
func stopStart(t *testing.T, d *Docker, k Key) {
	ctx := context.Background()
	rootInBox(t, d, k.Task)
	specHostsInBox(t, d, k.Task)
	if out, err := inBox(d, k.Task, "echo kept > /workspace/.stopped-mark"); err != nil {
		t.Fatalf("write a mark: %v: %s", err, out)
	}
	stoppedTwice(t, d, k)
	started, err := d.StartBox(ctx, k, domain.MainBox, specHosts, nil)
	if err != nil || started != domain.BoxStartedFromStop {
		t.Fatalf("start the stopped Box: %v, %v", started, err)
	}
	if out, err := inBox(d, k.Task, "cat /workspace/.stopped-mark && rm /workspace/.stopped-mark && docker info -f '{{.ServerVersion}}'"); err != nil {
		t.Fatalf("the started Box: %v: %s", err, out)
	}
	rootInBox(t, d, k.Task)
	specHostsInBox(t, d, k.Task)
	if started, err := d.StartBox(ctx, k, domain.MainBox, nil, nil); err != nil || started != domain.BoxWasRunning {
		t.Fatalf("starting a running Box: %v, %v", started, err)
	}
}

func stoppedTwice(t *testing.T, d *Docker, k Key) {
	t.Helper()
	ctx := context.Background()
	for range 2 {
		if err := d.StopBox(ctx, k, domain.MainBox); err != nil {
			t.Fatalf("stop the Box, and again: %v", err)
		}
	}
	tasks, err := d.List(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list: %v, %d tasks", err, len(tasks))
	}
	for _, c := range tasks[0].Containers {
		if c.Running == (c.Part == Box) {
			t.Errorf("after the stop %s is %s", c.Part, c.State)
		}
	}
}

// ownUID checks that the agent's shell runs on the host as the Box's own uid, and no process of the Box or the desk
// runs as a host account.
func ownUID(t *testing.T, d *Docker, task domain.TaskID) {
	if out, err := inBox(d, task, "(setsid nohup sleep 4242 >/dev/null 2>&1 </dev/null &)"); err != nil {
		t.Fatalf("start a process as the agent: %v: %s", err, out)
	}
	defer func() { _, _ = inBox(d, task, "pkill -f 'sleep 4242'") }()
	uid := ""
	for l := range strings.Lines(sh(t, "docker", "top", d.name(task, string(Box)), "-eo", "pid,uid,args")) {
		if f := strings.Fields(l); len(f) == 4 && f[2] == "sleep" && f[3] == "4242" {
			uid = f[1]
		}
	}
	if uid != DefaultBoxUID {
		t.Fatalf("the agent's process runs as host uid %q, want the Box's own uid %s", uid, DefaultBoxUID)
	}
	noHostAccount(t, d, task)
}

func noHostAccount(t *testing.T, d *Docker, task domain.TaskID) {
	for _, p := range []Part{Box, Desk} {
		if args, account := hostAccountIn(t, d.name(task, string(p))); account != "" {
			t.Fatalf("the %s runs %q as the host account %s", p, args, account)
		}
	}
}

// hostAccountIn names a process of the container that runs as an account of the host, and that account.
func hostAccountIn(t *testing.T, name string) (string, string) {
	for l := range strings.Lines(sh(t, "docker", "top", name, "-eo", "pid,uid,args")) {
		if f := strings.Fields(l); len(f) > 2 && f[0] != "PID" {
			if u, err := user.LookupId(f[1]); err == nil {
				return strings.Join(f[2:], " "), u.Username
			}
		}
	}
	return "", ""
}
