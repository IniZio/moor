package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// reopenLine is the line the runner types to a reopened task's agent in place of its prompt, and handoverFile where the
// new desk holds the conversation so far.
const (
	handoverFile = "/share/handover.md"
	reopenLine   = "[desk] This task was reopened after it ended. The conversation so far is in " + handoverFile + ". Read it first; files that were never pushed are gone."
)

// A task whose containers were released and that a message reopens starts in a new desk that holds the conversation so
// far in /share/handover.md, and its agent hears the reopen line and the message as one prompt, and not its first prompt
// again. Its first shell command makes the Box again, as the first run's did, though the first run's rows end with that
// Box asleep: it slept paused while the task was done, and went with the task's other containers when the keep window
// ended, so the new run meets none of it.
func TestAReopenedTasksAgentReadsTheConversationSoFarThenTheMessageAndItsFirstShellCommandStartsItsBoxAgain(t *testing.T) {
	l := newLazyTask(t, lazyOpts{env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	box := wakeBox(t, desk)
	firstBox := strings.TrimSpace(mustRun(t, "docker", "inspect", "-f", "{{.Id}}", box))
	first := firstRunEndsAsleep(t, l, desk, box)
	endKeepWindow(t, l.svc, l.id)
	eventually(t, 2*time.Minute, "the ended task's containers released", func() bool { return len(remaining(t, l.prefix)) == 0 })

	say(t, l, "now update the docs")
	eventually(t, 3*time.Minute, "the reopened task running", taskIs(t, l.db, l.id, domain.Running))
	var heard string
	eventually(t, 2*time.Minute, "the second run's agent hears the message", func() bool {
		out, _ := runCmd("docker", "exec", desk, "cat", "/desk/heard.log")
		heard = out
		return strings.Contains(out, "now update the docs")
	})
	checkTheSecondRunHeardTheHandover(t, l, desk, first, heard)
	checkTheReopenedRunHasANewBox(t, l, desk, box, firstBox)
	l.cancel(t)
}

func say(t *testing.T, l *lazyTask, text string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"text": text})
	post(t, l.pt, "/api/tasks/"+string(l.id)+"/input", b)
}

// firstRunEndsAsleep plays the first run to its publish and gives what its agent heard, with its Box paused and asleep.
func firstRunEndsAsleep(t *testing.T, l *lazyTask, desk, box string) string {
	t.Helper()
	deskWrite(t, desk, "/desk/page1.html", "<h1>Test added</h1>")
	deskWrite(t, desk, "/desk/script", "publish /desk/page1.html Added the test.\n")
	say(t, l, "also add a test")
	eventually(t, 2*time.Minute, "the first run's agent hears the line and the portal keeps it", func() bool {
		out, _ := runCmd("docker", "exec", desk, "cat", "/desk/heard.log")
		return strings.Contains(out, "also add a test") && slices.ContainsFunc(rowsOf[domain.MessageData](t, l.db, l.id, domain.KindMessage), func(d domain.MessageData) bool {
			return d.Role == domain.RolePerson && d.Text == "also add a test"
		})
	})
	deskWrite(t, desk, "/desk/go", "")
	eventually(t, 2*time.Minute, "the first run done on its publish", taskIs(t, l.db, l.id, domain.Done))
	first := deskRead(t, desk, "/desk/heard.log")
	eventually(t, time.Minute, "the done task's Box asleep", func() bool {
		s := l.boxStates(t)
		return len(s) > 0 && s[len(s)-1] == string(domain.BoxAsleep)
	})
	if got := containerState(t, box); got != "paused" {
		t.Fatalf("the done task's Box container is %s, want paused", got)
	}
	t.Logf("the paused Box holds %s", strings.TrimSpace(mustRun(t, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}", box)))
	return first
}

func checkTheSecondRunHeardTheHandover(t *testing.T, l *lazyTask, desk, first, heard string) {
	t.Helper()
	handover := deskRead(t, desk, handoverFile)
	prompt := deskRead(t, desk, promptFile)
	t.Logf("the first run's agent heard:\n%s", first)
	t.Logf("%s in the second run's desk:\n%s", handoverFile, handover)
	t.Logf("%s in the second run's desk: %q", promptFile, prompt)
	t.Logf("the second run's agent heard:\n%s", heard)
	t.Logf("the event rows of both runs:\n%s", rowsText(t, l))

	if want := reopenLine + "\n\nnow update the docs"; strings.TrimSpace(heard) != want {
		t.Errorf("the second run's agent heard %q, want the reopen line, a blank line and the message", heard)
	}
	if got, want := deskRead(t, desk, "/desk/prompt.heard"), reopenLine+"\n\nnow update the docs"; got != want {
		t.Errorf("the second run's first paste was %q, want the reopen line and the message in one paste %q", got, want)
	}
	wantInOrder(t, handover, []string{"> Fix the checkout", "Mia wrote", "> also add a test", "published", "line: Added the test.", "run 1 ended: done", "Nothing was left out."})
	if strings.Contains(handover, "now update the docs") {
		t.Errorf("the summary tells the message that reopened the task, which the agent hears after it")
	}
}

func checkTheReopenedRunHasANewBox(t *testing.T, l *lazyTask, desk, box, firstBox string) {
	t.Helper()
	out, errOut, code := deskShell(t, desk, "hostname")
	if host := strings.TrimSpace(mustRun(t, "docker", "exec", desk, "hostname")); code != 0 || strings.TrimSpace(out) == host {
		t.Fatalf("the reopened run's first Box command exited %d with %q (desk %q): %s", code, out, host, errOut)
	}
	if n := l.creates.count("box"); n != 2 {
		t.Errorf("%d Box containers created, want one per run", n)
	}
	if _, err := runCmd("docker", "inspect", firstBox); err == nil {
		t.Errorf("the first run's Box container %.12s is left after the reopen", firstBox)
	}
	if got := containerState(t, box); got != "running" {
		t.Errorf("the reopened run's Box container is %s, want running", got)
	}
	want := []string{string(domain.BoxStarting), string(domain.BoxReady), string(domain.BoxAsleep), string(domain.BoxStarting), string(domain.BoxReady)}
	if s := l.boxStates(t); !slices.Equal(s, want) {
		t.Errorf("Box rows %q, want %q: the first run's, then the second's own", s, want)
	}
}

func rowsText(t *testing.T, l *lazyTask) string {
	rows, err := l.db.EventsAfter(context.Background(), l.id, 0, 1000)
	must(t, err)
	var b strings.Builder
	for _, r := range rows {
		data := string(r.Data)
		if len(data) > 180 {
			data = data[:180] + "…"
		}
		fmt.Fprintf(&b, "%3d %s %-9s %s\n", r.Seq, r.At.UTC().Format("15:04:05"), r.Kind, data)
	}
	return b.String()
}

// wantInOrder fails the test unless each of words is in got after the one before it.
func wantInOrder(t *testing.T, got string, words []string) {
	t.Helper()
	at := 0
	for _, w := range words {
		i := strings.Index(got[at:], w)
		if i < 0 {
			t.Fatalf("%q is not after %q in order:\n%s", w, got[:at], got)
		}
		at += i
	}
}
