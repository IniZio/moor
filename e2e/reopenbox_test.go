package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A reopened task's containers are new, so its first shell command makes the Box again, as the first run's did, even
// though the first run's rows end with that Box asleep: it slept paused while the task was done, and went with the
// task's other containers when the keep window ended, so the new run meets none of it.
func TestAReopenedTasksFirstShellCommandStartsItsBoxAgain(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=30s"}})
	desk := l.name("desk")
	box := wakeBox(t, desk)
	first := strings.TrimSpace(mustRun(t, "docker", "inspect", "-f", "{{.Id}}", box))
	l.pt.call(t, "POST", "/api/tasks/"+string(l.id)+"/end", nil, nil)
	eventually(t, time.Minute, "the done task's Box asleep", func() bool {
		s := l.boxStates(t)
		return len(s) > 0 && s[len(s)-1] == string(domain.BoxAsleep)
	})
	if got := containerState(t, box); got != "paused" {
		t.Fatalf("the done task's Box container is %s, want paused", got)
	}
	t.Logf("the paused Box holds %s", strings.TrimSpace(mustRun(t, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", box)))
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })

	line := domain.MessageData{Role: domain.RolePerson, By: "mia", Text: "also add a test", Source: domain.SourceTyped, ID: "reopen-line", Held: domain.HeldStart}
	_, err := l.svc.Reopen(context.Background(), l.id, line)
	must(t, err)
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, l.db, l.id, domain.Running))
	out, errOut, code := deskShell(t, desk, "hostname")
	if host := strings.TrimSpace(mustRun(t, "docker", "exec", desk, "hostname")); code != 0 || strings.TrimSpace(out) == host {
		t.Fatalf("the reopened run's first Box command exited %d with %q (desk %q): %s", code, out, host, errOut)
	}
	if n := l.creates.count("box"); n != 2 {
		t.Errorf("%d Box containers created, want one per run", n)
	}
	if _, err := runCmd("docker", "inspect", first); err == nil {
		t.Errorf("the first run's Box container %.12s is left after the reopen", first)
	}
	if got := containerState(t, box); got != "running" {
		t.Errorf("the reopened run's Box container is %s, want running", got)
	}
	want := []string{string(domain.BoxStarting), string(domain.BoxReady), string(domain.BoxAsleep), string(domain.BoxStarting), string(domain.BoxReady)}
	if s := l.boxStates(t); !slices.Equal(s, want) {
		t.Errorf("Box rows %q, want %q: the first run's, then the second's own", s, want)
	}
	l.cancel(t)
}
