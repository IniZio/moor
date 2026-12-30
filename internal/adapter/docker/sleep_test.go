package docker

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// The server answers each line with its pid, the connection's number and a counter, and holds 150 MiB for the sleep to
// push out. The client holds one connection and sends a line at start and at each SIGUSR2.
const (
	counterServer = `const net = require('net');
let n = 0, conns = 0;
globalThis.held = Buffer.alloc(150 << 20, 1);
net.createServer(s => {
  const id = ++conns;
  console.log('connection', id);
  s.on('data', () => s.write(process.pid + ' ' + id + ' ' + (++n) + '\n'));
}).listen(4242, '127.0.0.1', () => console.log('listening'));`
	counterClient = `const net = require('net'), fs = require('fs');
const s = net.connect(4242, '127.0.0.1', () => { console.log('connected'); s.write('hit\n'); });
s.on('data', d => { console.log('data', String(d)); fs.appendFileSync('/tmp/replies', d); });
s.on('error', e => console.log('error', e.message));
s.on('close', () => console.log('closed'));
process.on('SIGUSR2', () => s.write('hit\n'));
setInterval(() => {}, 1 << 30);`
)

type asleepBox struct {
	d   *Docker
	key Key
	box string
}

func upForSleep(t *testing.T, task domain.TaskID) asleepBox {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: task, Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	return asleepBox{d: d, key: key, box: d.name(task, string(Box))}
}

func (b asleepBox) cgroup(t *testing.T) string {
	t.Helper()
	dir, err := b.d.cgroupDir(context.Background(), sh(t, "docker", "inspect", "-f", "{{.Id}}", b.box))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func cgroupNumber(t *testing.T, dir, file, field string) uint64 {
	t.Helper()
	b, err := os.ReadFile(dir + "/" + file)
	if err != nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		if field == "" && len(f) == 1 || len(f) == 2 && f[0] == field {
			n, err := strconv.ParseUint(f[len(f)-1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("%s/%s has no %q", dir, file, field)
	return 0
}

func (b asleepBox) inspect(t *testing.T, format string) string {
	t.Helper()
	return sh(t, "docker", "inspect", "-f", format, b.box)
}

// startCounter runs the server and the client in the Box and gives the client's first answer.
// logCounter tells how the server and the client stand when the test failed.
func (b asleepBox) logCounter(t *testing.T) {
	if t.Failed() {
		out, _ := inBox(b.d, b.key.Task, "tail -n 20 /tmp/srv.log /tmp/client.log; ls -l /tmp/replies; ss -tn | grep 4242; ps -eo pid,stat,args | grep '[n]ode'")
		t.Logf("the server and the client:\n%s", out)
	}
}

func (b asleepBox) waitListening(t *testing.T) {
	t.Helper()
	var out string
	var err error
	for range 150 {
		if out, err = inBox(b.d, b.key.Task, "(exec 3<>/dev/tcp/127.0.0.1/4242) 2>&1"); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("the server never listened: %v: %s", err, out)
}

func (b asleepBox) startCounter(t *testing.T) string {
	t.Helper()
	for name, src := range map[string]string{"srv.js": counterServer, "client.js": counterClient} {
		if out, err := inBox(b.d, b.key.Task, "cat >/tmp/"+name+" <<'EOF'\n"+src+"\nEOF"); err != nil {
			t.Fatalf("write %s: %v: %s", name, err, out)
		}
	}
	t.Cleanup(func() { b.logCounter(t) })
	if out, err := inBox(b.d, b.key.Task, "(setsid nohup node /tmp/srv.js >/tmp/srv.log 2>&1 </dev/null &)"); err != nil {
		t.Fatalf("start the server: %v: %s", err, out)
	}
	b.waitListening(t)
	if out, err := inBox(b.d, b.key.Task, "(setsid nohup node /tmp/client.js >/tmp/client.log 2>&1 </dev/null &)"); err != nil {
		t.Fatalf("start the client: %v: %s", err, out)
	}
	return b.reply(t, 1)
}

// sleepAndCheck sleeps the Box and checks it is paused, uses no cpu for 2 s, and holds less memory than before.
func (b asleepBox) sleepAndCheck(t *testing.T, dir string, before uint64) {
	t.Helper()
	t0 := time.Now()
	slept, err := b.d.SleepBox(context.Background(), b.key, domain.MainBox)
	if err != nil {
		t.Fatalf("sleep: %v", err)
	}
	t.Logf("asleep after %.1f s: it held %d bytes in memory and %d in swap, from %d in memory", time.Since(t0).Seconds(), slept.Memory, slept.Swap, before)
	t.Logf("docker inspect of the paused Box: State.Status, State.Running, State.Paused = %s", b.inspect(t, "{{.State.Status}} {{.State.Running}} {{.State.Paused}}"))
	if got := b.inspect(t, "{{.State.Status}} {{.State.Paused}}"); got != "paused true" {
		t.Errorf("the sleeping Box is %q, want paused", got)
	}
	cpu := cgroupNumber(t, dir, "cpu.stat", "usage_usec")
	time.Sleep(2 * time.Second)
	if now := cgroupNumber(t, dir, "cpu.stat", "usage_usec"); now != cpu {
		t.Errorf("the sleeping Box used %d us of cpu in 2 s, want none", now-cpu)
	}
	if after := cgroupNumber(t, dir, "memory.current", ""); after >= before || slept.Memory >= before {
		t.Errorf("the sleeping Box holds %d bytes (the answer says %d), from %d: its memory did not fall", after, slept.Memory, before)
	}
}

func TestSleepBoxHoldsProcessAndConnection(t *testing.T) {
	t.Parallel()
	b := upForSleep(t, "slept")
	ctx := context.Background()
	first := b.startCounter(t)
	if got := b.start(t); got != domain.BoxWasRunning {
		t.Fatalf("a start of a running Box did %d, want %d", got, domain.BoxWasRunning)
	}
	dir := b.cgroup(t)
	before := cgroupNumber(t, dir, "memory.current", "")

	b.sleepAndCheck(t, dir, before)

	t0 := time.Now()
	woke, err := b.d.StartBox(ctx, b.key, domain.MainBox, nil, nil)
	if err != nil || woke != domain.BoxWokeFromSleep {
		t.Fatalf("wake: %v, %v", woke, err)
	}
	t.Logf("awake after %.2f s", time.Since(t0).Seconds())
	if out, err := inBox(b.d, b.key.Task, "kill -USR2 $(pgrep -f '[n]ode /tmp/client.js')"); err != nil {
		t.Fatalf("ask on the open connection: %v: %s", err, out)
	}
	second := b.reply(t, 2)
	pid, conn, n := fields3(t, first)
	pid2, conn2, n2 := fields3(t, second)
	if pid2 != pid || conn2 != conn || n2 != n+1 {
		t.Errorf("the server answered %q before the sleep and %q after, want the same pid and connection and the counter one higher", first, second)
	}
	if got, want := b.inspect(t, "{{.HostConfig.MemorySwap}}"), b.inspect(t, "{{.HostConfig.Memory}}"); got != want {
		t.Errorf("the woken Box's memory with swap is %s, want its memory %s", got, want)
	}
}

func (b asleepBox) start(t *testing.T) domain.BoxStart {
	t.Helper()
	got, err := b.d.StartBox(context.Background(), b.key, domain.MainBox, nil, nil)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return got
}

func (b asleepBox) reply(t *testing.T, n int) string {
	t.Helper()
	var out string
	for range 150 {
		out, _ = inBox(b.d, b.key.Task, "test -s /tmp/replies && cat /tmp/replies")
		if ls := strings.Fields(out); len(ls) >= 3*n {
			return strings.Join(ls[3*(n-1):3*n], " ")
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("the client has no answer %d: %q", n, out)
	return ""
}

func fields3(t *testing.T, reply string) (pid, conn string, n int) {
	t.Helper()
	f := strings.Fields(reply)
	if len(f) != 3 {
		t.Fatalf("reply %q, want a pid, a connection and a counter", reply)
	}
	c, err := strconv.Atoi(f[2])
	if err != nil {
		t.Fatal(err)
	}
	return f[0], f[1], c
}

func TestSleepBoxTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	b := upForSleep(t, "twice")
	ctx := context.Background()
	if _, err := b.d.SleepBox(ctx, b.key, domain.MainBox); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	const shape = "{{.Id}} {{.State.Status}} {{.State.StartedAt}} {{.RestartCount}} {{.HostConfig.Memory}} {{.HostConfig.MemorySwap}}"
	before := b.inspect(t, shape)
	again, err := b.d.SleepBox(ctx, b.key, domain.MainBox)
	if err != nil {
		t.Fatalf("sleep again: %v", err)
	}
	if again.Memory == 0 {
		t.Errorf("a second sleep answered %+v, want what the Box holds", again)
	}
	if after := b.inspect(t, shape); after != before {
		t.Errorf("a second sleep changed the Box from %q to %q", before, after)
	}
	if left := sh(t, "docker", "ps", "-aq", "--filter", "name="+b.d.cfg.Prefix+sleepName); left != "" {
		t.Errorf("the helper containers %q are left", left)
	}
}

func TestSleepBoxStopAndRemove(t *testing.T) {
	t.Parallel()
	b := upForSleep(t, "stopsleep")
	ctx := context.Background()
	if _, err := b.d.SleepBox(ctx, b.key, domain.MainBox); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	for range 2 {
		if err := b.d.StopBox(ctx, b.key, domain.MainBox); err != nil {
			t.Fatalf("stop the sleeping Box: %v", err)
		}
	}
	if got := b.inspect(t, "{{.State.Status}} {{.HostConfig.MemorySwap}}=={{.HostConfig.Memory}}"); !strings.HasPrefix(got, "exited ") || !isEqualPair(got) {
		t.Errorf("the stopped Box is %q, want exited with its memory as its limit with swap", got)
	}
	if got := b.start(t); got != domain.BoxStartedFromStop {
		t.Fatalf("a start of a stopped Box did %d, want %d", got, domain.BoxStartedFromStop)
	}
	if _, err := b.d.SleepBox(ctx, b.key, domain.MainBox); err != nil {
		t.Fatalf("sleep again: %v", err)
	}
	if err := b.d.Down(ctx, b.key); err != nil {
		t.Fatalf("remove the task with a sleeping Box: %v", err)
	}
	if out, err := exec.Command("docker", "inspect", b.box).CombinedOutput(); err == nil {
		t.Errorf("the sleeping Box is still there after its task was removed: %s", out)
	}
}

func isEqualPair(s string) bool {
	_, rest, _ := strings.Cut(s, " ")
	a, b, _ := strings.Cut(rest, "==")
	return a != "" && a == b
}
