package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A reopened task's containers are new, so its first shell command makes the Box again, as the first run's did, even
// though the first run's rows end with that Box stopped.
func TestAReopenedTasksFirstShellCommandStartsItsBoxAgain(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	wakeBox(t, desk)
	l.pt.call(t, "POST", "/api/tasks/"+string(l.id)+"/end", nil, nil)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })
	if s := l.boxStates(t); len(s) == 0 || s[len(s)-1] != string(domain.BoxStopped) {
		t.Fatalf("the first run's Box rows %q, want them to end stopped", s)
	}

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
	l.cancel(t)
}
