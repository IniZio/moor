package e2e

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A person writes a file in their Box over ssh, puts the Box to sleep, which pauses it, frees its slot and ends the ssh
// session still open into it. A new ssh is refused with the sentence and leaves it asleep; Start wakes it with the file.
func TestAHeldBoxPutToSleepRefusesSSHUntilStartWakesItWithItsFiles(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	portal := headerProxy(t, l.pt.addr, "Mia")
	resp, err := http.Post(portal+"/api/boxes", "application/json", strings.NewReader(`{"name":"api"}`))
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("make Box api: %s", resp.Status)
	}
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	b, err := l.db.BoxNamed(context.Background(), "Mia", "api")
	must(t, err)
	eventually(t, time.Minute, "Box api holding a slot", func() bool { return roomHolds(t, l, b.Key) })
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	if out, err := c.ssh(c.host, "echo kept > ~/note.txt").CombinedOutput(); err != nil {
		t.Fatalf("write a file over ssh: %v %q", err, out)
	}
	ends := sshLeftOpen(t, c)
	postWant(t, portal+"/api/boxes/api/sleep", http.StatusNoContent)
	ends(15 * time.Second)
	states := heldStates(t, b.Key)
	if !slices.ContainsFunc(states, func(s string) bool { return strings.HasSuffix(s, "-box=paused") }) {
		t.Fatalf("the asleep Box's containers %q, want its Box paused", states)
	}
	eventually(t, time.Minute, "the asleep Box's slot free", func() bool { return !roomHolds(t, l, b.Key) })
	sshRefusedAsleep(t, l, c, b.Key)
	postWant(t, portal+"/api/boxes/api/start", http.StatusNoContent)
	out, err := c.ssh(c.host, "cat ~/note.txt").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "kept" {
		t.Fatalf("ssh api.moor after Start: %v %q, want the file", err, out)
	}
	t.Logf("woken by Start: %q, containers %q", out, heldStates(t, b.Key))
	del, err := http.NewRequest(http.MethodDelete, portal+"/api/boxes/api", nil)
	must(t, err)
	resp, err = http.DefaultClient.Do(del)
	must(t, err)
	_ = resp.Body.Close()
	eventually(t, time.Minute, "Box api gone from the list", func() bool { return heldSSHName(t, portal, "api") == "-" })
	l.cancel(t)
}

// A person writes a file in their Box over ssh and leaves it unused, so it goes to sleep by itself after its short
// sleep-after, which pauses it and frees its slot. A new ssh by its name still wakes it and finds the file.
func TestAHeldBoxAsleepAfterNoUseWakesOnSSHWithItsFiles(t *testing.T) {
	l := newLazyTask(t, lazyOpts{runner: []string{"-slots", "4"}})
	ctx := context.Background()
	ms, err := l.db.Machines(ctx)
	must(t, err)
	if len(ms) == 0 {
		t.Fatal("no host is linked")
	}
	now := time.Now()
	b, err := l.db.MakeBox(ctx, domain.Box{Owner: "Mia", Name: "api", Host: ms[0].ID, State: domain.HeldBoxCreating, SleepAfter: 20 * time.Second, CreatedAt: now, ChangedAt: now})
	must(t, err)
	portal := headerProxy(t, l.pt.addr, "Mia")
	eventually(t, 3*time.Minute, "Box api running with its ssh name", func() bool { return heldSSHName(t, portal, "api") == "api.moor" })
	c, ok := sshSetUp(t, l, "main")
	if !ok {
		return
	}
	c.host = "api.moor"
	if out, err := c.ssh(c.host, "echo kept > ~/note.txt").CombinedOutput(); err != nil {
		t.Fatalf("write a file over ssh: %v %q", err, out)
	}
	asleepByItself(t, l, b.Key)
	out, err := c.ssh(c.host, "cat ~/note.txt").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "kept" {
		t.Fatalf("ssh api.moor to the Box asleep after no use: %v %q, want it woken with the file", err, out)
	}
	if got, err := l.db.BoxByKey(ctx, b.Key); err != nil || got.State != domain.HeldBoxRunning {
		t.Fatalf("after the ssh the Box reads %+v, %v, want running", got.State, err)
	}
	t.Logf("woken by ssh: %q, containers %q", out, heldStates(t, b.Key))
	deleteBoxAPI(t, l)
	l.cancel(t)
}

// asleepByItself waits for the held Box key to sleep after no use, and checks its row marks no sleep by hand and its
// containers are paused.
func asleepByItself(t *testing.T, l *lazyTask, key domain.TaskID) {
	t.Helper()
	eventually(t, 2*time.Minute, "Box api asleep by itself", func() bool {
		got, err := l.db.BoxByKey(context.Background(), key)
		return err == nil && got.State == domain.HeldBoxAsleep
	})
	if got, err := l.db.BoxByKey(context.Background(), key); err != nil || !got.ReachWakes() || got.Reason != "" {
		t.Fatalf("the Box asleep after no use reads %q, %v, want no reason and a reach that wakes it", got.Reason, err)
	}
	if states := heldStates(t, key); !slices.ContainsFunc(states, func(s string) bool { return strings.HasSuffix(s, "-box=paused") }) {
		t.Fatalf("the asleep Box's containers %q, want its Box paused", states)
	}
}

// sshRefusedAsleep checks that an ssh into c's host, a Box put to sleep by hand, is refused with the sentence and leaves
// the Box key asleep 5 s on.
func sshRefusedAsleep(t *testing.T, l *lazyTask, c *sshClient, key domain.TaskID) {
	t.Helper()
	const refused = "Box api was put to sleep; moor box start api wakes it."
	if out, err := c.ssh(c.host, "true").CombinedOutput(); err == nil || !strings.Contains(string(out), refused) {
		t.Fatalf("ssh %s to the Box put to sleep: %v %q, want it refused with %q", c.host, err, out, refused)
	}
	time.Sleep(5 * time.Second)
	if got, err := l.db.BoxByKey(context.Background(), key); err != nil || got.State != domain.HeldBoxAsleep {
		t.Fatalf("5 s after the refused ssh the Box reads %+v, %v, want asleep", got.State, err)
	}
}

// sshLeftOpen opens an ssh session into c's host that runs on, and gives a check that it ends within a wait.
func sshLeftOpen(t *testing.T, c *sshClient) func(time.Duration) {
	t.Helper()
	open := c.ssh(c.host, "echo up; exec sleep 600")
	var said bytes.Buffer
	open.Stderr = &said
	up, err := open.StdoutPipe()
	must(t, err)
	must(t, open.Start())
	if line, err := bufio.NewReader(up).ReadString('\n'); err != nil || line != "up\n" {
		t.Fatalf("an ssh session left open in %s: %q, %v", c.host, line, err)
	}
	ended := make(chan error, 1)
	go func() { ended <- open.Wait() }()
	return func(wait time.Duration) {
		t.Helper()
		select {
		case err := <-ended:
			t.Logf("the open ssh session ended: %v %q", err, said.String())
		case <-time.After(wait):
			_ = open.Process.Kill()
			t.Fatalf("the ssh session open into %s still ran %s on", c.host, wait)
		}
	}
}

func postWant(t *testing.T, url string, want int) {
	t.Helper()
	resp, err := http.Post(url, "application/json", nil)
	must(t, err)
	_ = resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("POST %s: %s, want %d", url, resp.Status, want)
	}
}

// roomHolds says whether the room the host's last pass stored names the held Box key among what holds its slots.
func roomHolds(t *testing.T, l *lazyTask, key domain.TaskID) bool {
	t.Helper()
	ms, err := l.db.Machines(context.Background())
	must(t, err)
	return slices.ContainsFunc(ms, func(m domain.Machine) bool {
		return m.Room != nil && slices.ContainsFunc(m.Room.Boxes, func(h domain.BoxHolder) bool { return h.Key == key })
	})
}

// heldStates is each container of the held Box key with its Docker state.
func heldStates(t *testing.T, key domain.TaskID) []string {
	t.Helper()
	out := mustRun(t, "docker", "ps", "-a", "--filter", "label=moor.task="+string(key), "--format", "{{.Names}} {{.State}}")
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(out), " ", "="))
}
