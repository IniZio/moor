package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A person writes a file in their Box over ssh and starts a task in the Box, whose agent reads that file from its Box
// and writes another beside its work tree. Once the task ends both files are in the Box, the Box is the person's
// again, and a second task in the same Box finds the first one's tree.
func TestATaskStartedInAHeldBoxWorksInItAndLeavesItsFilesThere(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	if out, err := c.ssh(c.host, "echo kept > ~/note.txt").CombinedOutput(); err != nil {
		t.Fatalf("write a file over ssh: %v %q", err, out)
	}
	first := startInBox(t, l, b.Key)
	got := playTools(t, l.prefix+"-"+string(first)+"-desk",
		call("box_exec", map[string]any{"name": "main", "command": "cat ~/note.txt > /workspace/seen.txt && pwd >> /workspace/seen.txt && touch first-was-here"})+held, 1)
	wantText(t, "box_exec main in Box api", got[0], `^exit 0 after `)
	_, err = l.svc.End(context.Background(), first)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == "" && got.State == domain.HeldBoxRunning
	})
	out, err := c.ssh(c.host, "cat ~/note.txt /workspace/seen.txt").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "kept\nkept\n/workspace/") {
		t.Fatalf("the Box after the task holds %q, %v, want the person's file and the task's", out, err)
	}
	second := startInBox(t, l, b.Key)
	got = playTools(t, l.prefix+"-"+string(second)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "ls first-was-here"})+held, 1)
	wantText(t, "box_exec main in the second task", got[0], `^first-was-here\nexit 0 after `)
	t.Logf("Box api after the first task: %q; the second task found: %q", out, got[0].text)
	_, err = l.svc.Cancel(context.Background(), second)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back again", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == ""
	})
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
	l.cancel(t)
}

// A person writes a file in their Box over ssh and puts it to sleep, then starts a task in it: the task wakes the Box
// and its agent reads the file.
func TestATaskStartedInAnAsleepHeldBoxWakesItAndReadsItsFile(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	if out, err := c.ssh(c.host, "echo kept > ~/note.txt").CombinedOutput(); err != nil {
		t.Fatalf("write a file over ssh: %v %q", err, out)
	}
	postWant(t, portal+"/api/boxes/api/sleep", http.StatusNoContent)
	if got, err := l.db.BoxByKey(context.Background(), b.Key); err != nil || got.State != domain.HeldBoxAsleep {
		t.Fatalf("Box api after its sleep reads %+v, %v, want asleep", got.State, err)
	}
	id := startInBox(t, l, b.Key)
	got := playTools(t, l.prefix+"-"+string(id)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "cat ~/note.txt"})+held, 1)
	wantText(t, "box_exec main in the woken Box api", got[0], `^kept\nexit 0 after `)
	if row, err := l.db.BoxByKey(context.Background(), b.Key); err != nil || row.State != domain.HeldBoxRunning || row.Task != id {
		t.Fatalf("Box api while the task works reads %+v, %v, want running with task %s", row, err, id)
	}
	t.Logf("the task in the woken Box read %q", got[0].text)
	_, err = l.svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == ""
	})
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
	l.cancel(t)
}

// startInBox queues Mia's task in her Box key as POST /api/tasks with a box does, the lazy rig having no GitHub App
// for the API's repository check, and waits for the Box's host to run it.
func startInBox(t *testing.T, l *lazyTask, key domain.TaskID) domain.TaskID {
	t.Helper()
	id := queueInBox(t, l, key)
	eventually(t, 3*time.Minute, "the task in Box "+string(key)+" running", taskIs(t, l.db, id, domain.Running))
	return id
}

// queueInBox queues Mia's task in her Box key as a start that waits does, and returns at once.
func queueInBox(t *testing.T, l *lazyTask, key domain.TaskID) domain.TaskID {
	t.Helper()
	ctx := context.Background()
	id, err := l.db.NextTaskID(ctx)
	must(t, err)
	_, err = l.svc.StartByPerson(ctx, task.StartInput{
		ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "go", By: "Mia", InBox: key,
		Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	})
	must(t, err)
	return id
}

// A first task works in a held Box and writes a file there. A second, started with wait, queues behind it and does not
// run while the first works; once the first is ended it starts in the Box and reads the first one's file.
func TestATaskStartedWithWaitInABusyHeldBoxStartsWhenTheFirstEndsAndReadsItsFile(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	first := startInBox(t, l, b.Key)
	got := playTools(t, l.prefix+"-"+string(first)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "echo first > /workspace/first.txt"})+held, 1)
	wantText(t, "box_exec main in the first task", got[0], `^exit 0 after `)
	second := queueInBox(t, l, b.Key)
	time.Sleep(10 * time.Second)
	if st, err := l.db.Load(context.Background(), second); err != nil || st.State != domain.Queued {
		t.Fatalf("the waiting task is %s, %v while the first works, want queued", st.State, err)
	}
	_, err = l.svc.End(context.Background(), first)
	must(t, err)
	eventually(t, 3*time.Minute, "the waiting task running", taskIs(t, l.db, second, domain.Running))
	got = playTools(t, l.prefix+"-"+string(second)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "cat /workspace/first.txt"})+held, 1)
	wantText(t, "box_exec main in the second task", got[0], `^first\nexit 0 after `)
	_, err = l.svc.Cancel(context.Background(), second)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == ""
	})
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
	l.cancel(t)
}
