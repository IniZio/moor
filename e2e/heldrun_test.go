package e2e

import (
	"context"
	"net/http"
	"slices"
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

// A person's own agent makes a Box over MCP and runs a command in it with no task there: the command starts in
// /workspace, as ssh does, and box_exec_wait reaches the same exec. Once a task works in the Box the same name still
// runs commands, and the agent deletes the Box at the end.
func TestAPersonsAgentRunsCommandsInAHeldBoxWithNoTaskAndWhileATaskWorksInIt(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	var minted struct{ Token string }
	l.pt.call(t, "POST", "/api/service-tokens", map[string]string{"name": "e2e"}, &minted)
	endpoint := "http://" + l.pt.addr + "/mcp"
	tool := func(name string, args map[string]any) string { return callTool(t, endpoint, minted.Token, name, args) }
	tool("box_new", map[string]any{"name": "ops"})
	eventually(t, 3*time.Minute, "Box ops running with its ssh name", func() bool { return strings.Contains(tool("box_list", nil), `"ssh":"ops.moor"`) })
	b, err := l.db.BoxNamed(context.Background(), domain.ServicePerson("e2e"), "ops")
	must(t, err)

	ran := tool("box_exec", map[string]any{"name": "ops", "command": "pwd; echo hi"})
	if !strings.HasPrefix(ran, "/workspace\nhi\nexit 0 after ") {
		t.Fatalf("box_exec in Box ops with no task answers %q, want /workspace, hi and exit 0", ran)
	}
	waited := tool("box_exec_wait", map[string]any{"name": "ops", "exec": 1})
	if !strings.HasPrefix(waited, "/workspace\nhi\nexit 0 after ") {
		t.Fatalf("box_exec_wait on exec 1 answers %q, want the same output and exit 0", waited)
	}

	id := startInBox(t, l, b.Key)
	again := tool("box_exec", map[string]any{"name": "ops", "command": "echo still; ls /share >/dev/null 2>&1; echo done"})
	if !strings.HasPrefix(again, "still\ndone\nexit 0 after ") {
		t.Fatalf("box_exec in Box ops while task %s works answers %q", id, again)
	}
	t.Logf("no task: %q; waited: %q; while task %s works: %q", ran, waited, id, again)
	_, err = l.svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, 2*time.Minute, "Box ops given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == ""
	})
	if gone := tool("box_delete", map[string]any{"name": "ops"}); gone != "Box ops is deleted.\n" {
		t.Errorf("box_delete answers %q", gone)
	}
	eventually(t, time.Minute, "Box ops gone from the list", func() bool { return !strings.Contains(tool("box_list", nil), `"ssh":"ops.moor"`) })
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

// The repository's setup line writes a file. The first task in a held Box runs it in the work tree its start checked
// out there and reads the file; a second task in the same Box finds that tree, runs no setup and still reads the file.
func TestTheFirstTaskInAHeldBoxRunsItsRepositorysSetupLineAndASecondDoesNot(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: "echo installed > setup-ran.txt\n", runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	setupNotes := func(id domain.TaskID) []string {
		return slices.DeleteFunc(noteTexts(t, l.pt, id), func(n string) bool { return !strings.HasPrefix(n, domain.PhaseSetup+": ") })
	}
	first := startInBox(t, l, b.Key)
	mainReady(t, l, first)
	got := playTools(t, l.prefix+"-"+string(first)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "cat setup-ran.txt; pwd"})+held, 1)
	wantText(t, "box_exec main in the first task", got[0], `^installed\n/workspace/shop-web\nexit 0 after `)
	if notes := setupNotes(first); len(notes) != 1 {
		t.Fatalf("the first task's setup notes are %q, want one", notes)
	}
	notedBefore(t, l, first, domain.PhaseSetup, domain.PhasePrompt)
	_, err = l.svc.End(context.Background(), first)
	must(t, err)
	eventually(t, 2*time.Minute, "Box api given back", func() bool {
		got, err := l.db.BoxByKey(context.Background(), b.Key)
		return err == nil && got.Task == "" && got.State == domain.HeldBoxRunning
	})
	second := startInBox(t, l, b.Key)
	mainReady(t, l, second)
	got = playTools(t, l.prefix+"-"+string(second)+"-desk", call("box_exec", map[string]any{"name": "main", "command": "cat setup-ran.txt"})+held, 1)
	wantText(t, "box_exec main in the second task", got[0], `^installed\nexit 0 after `)
	if notes := setupNotes(second); len(notes) != 0 {
		t.Errorf("the second task's setup notes are %q, want none", notes)
	}
	t.Logf("the first task's setup: %q; the second task read: %q", setupNotes(first), got[0].text)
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

// A failing setup line in a held Box is on the task's rows as a task's own Box has it, before the prompt: the task is
// handed over and its commands run.
func TestAFailingSetupLineInAHeldBoxIsNotedBeforeThePromptAndLeavesTheTaskRunning(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: "echo installing deps; echo 'no such package: left-pad' >&2; exit 4\n", runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	id := startInBox(t, l, b.Key)
	mainReady(t, l, id)
	desk := l.prefix + "-" + string(id) + "-desk"
	eventually(t, time.Minute, "a note ends the setup step", func() bool {
		return slices.ContainsFunc(noteTexts(t, l.pt, id), func(n string) bool { return strings.HasPrefix(n, domain.PhaseSetupFailed+": ") })
	})
	if out, errOut, code := deskShell(t, desk, "echo still-here"); code != 0 || out != "still-here\n" {
		t.Errorf("the first command after the failed setup exited %d with %q: %s", code, out, errOut)
	}
	notedBefore(t, l, id, domain.PhaseSetupFailed, domain.PhasePrompt)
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

// notedBefore waits for task id's first note of phase then, and fails unless its first of phase first comes before it.
func notedBefore(t *testing.T, l *lazyTask, id domain.TaskID, first, then string) {
	t.Helper()
	var notes []string
	at := func(phase string) int {
		return slices.IndexFunc(notes, func(n string) bool { p, _ := domain.NotePhase(n); return p == phase })
	}
	eventually(t, time.Minute, "a note "+then+" for task "+string(id), func() bool {
		notes = noteTexts(t, l.pt, id)
		return at(then) >= 0
	})
	if i, j := at(first), at(then); i < 0 || i > j {
		t.Errorf("task %s's notes are %q, want %q before %q", id, notes, first, then)
	}
}

// mainReady waits for task id's main Box to read ready, which follows the setup line its start runs.
func mainReady(t *testing.T, l *lazyTask, id domain.TaskID) {
	t.Helper()
	eventually(t, 3*time.Minute, "main of "+string(id)+" ready", func() bool {
		rows, err := l.db.EventsAfter(context.Background(), id, 0, 1000)
		must(t, err)
		return slices.Contains(domain.BoxStatesOf(rows), domain.NamedBox{Name: domain.MainBox, State: domain.BoxReady, Detail: "Box api of Mia"})
	})
}
