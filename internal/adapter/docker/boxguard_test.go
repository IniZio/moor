package docker

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// notes keeps every note an Up told, for a test that reads the memory guard's row.
type notes struct {
	mu   sync.Mutex
	rows []string
}

func (n *notes) note(phase, detail string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.rows = append(n.rows, domain.NoteText(phase, detail))
}

func (n *notes) memory() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, r := range n.rows {
		if phase, _ := domain.NotePhase(r); phase == domain.PhaseMemory {
			out = append(out, r)
		}
	}
	return out
}

// boxImage is an image made in the Box from its own tail and sleep, so a test that runs a nested container pulls nothing.
const boxImage = "moor-nested:1"

func localImage(t *testing.T, d *Docker, task domain.TaskID) {
	t.Helper()
	if out, err := inBox(d, task, `tar -chf - $(ldd /usr/bin/tail /usr/bin/sleep | grep -o '/[^ ]*' | sort -u) /usr/bin/tail /usr/bin/sleep 2>/dev/null | docker import - `+boxImage); err != nil {
		t.Fatalf("make an image in the Box: %v: %s", err, out)
	}
}

// limitedTo1G is a note that, once the task's containers started and before the guard reads it, checks the Box got half
// the machine's memory and then limits it to 1 GiB, which the test fills in seconds. Every note goes on to n.
func limitedTo1G(t *testing.T, box string, n *notes) func(phase, detail string) {
	t.Helper()
	return func(phase, detail string) {
		if phase == domain.PhaseStarted {
			limitedToHalf(t, box)
			sh(t, "docker", "update", "--memory", "1g", "--memory-swap", "1g", "--cpus", "1", box)
		}
		n.note(phase, detail)
	}
}

// guarded fails the test unless the Box's memory is split: its Docker in sys, work limited to the Box's memory less the
// reserve, and a command the desk runs in it lands in work.
func guarded(t *testing.T, d *Docker, task domain.TaskID, box string) {
	t.Helper()
	out := sh(t, "docker", "exec", "-u", "0", box, "sh", "-c", `cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/work/memory.max \
/sys/fs/cgroup/cgroup.subtree_control /proc/$(cat /run/user/`+DefaultBoxUID+`/docker.pid)/cgroup`)
	f := strings.Fields(out)
	if len(f) != 4 {
		t.Fatalf("the memory groups of %s: %q, want the Box's limit, work's, the controllers and dockerd's group", box, out)
	}
	limit, _ := strconv.ParseInt(f[0], 10, 64)
	if f[1] != strconv.FormatInt(limit-boxReserve, 10) || f[2] != "memory" || f[3] != "0::/sys" {
		t.Errorf("the memory groups of %s: %q, want work limited to %d, the memory controller on and dockerd in sys", box, out, limit-boxReserve)
	}
	if got, err := inBox(d, task, "id -u >/dev/null; tail -n 1 /proc/self/cgroup"); err != nil || got != "0::/work" {
		t.Errorf("a command of the desk in %s runs in %q, %v, want 0::/work", box, got, err)
	}
}

func upGuarded(t *testing.T, d *Docker, s Spec) *notes {
	t.Helper()
	n := &notes{}
	s.Note = n.note
	if err := d.Up(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if rows := n.memory(); len(rows) != 0 {
		t.Errorf("the memory guard rows of the start: %q, want none, as only an off guard writes one", rows)
	}
	return n
}

func TestEveryWayABoxComesUpSplitsItsMemoryBeforeItsCommandsRun(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "guard", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}
	upGuarded(t, d, spec)
	box := d.name(key.Task, string(Box))
	guarded(t, d, key.Task, box)

	if err := d.StopBox(ctx, key, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Log("after a sleep and a wake")
	guarded(t, d, key.Task, box)

	sh(t, "docker", "exec", "-u", "0", box, "sh", "-c", "kill $(cat /run/user/"+DefaultBoxUID+"/docker.pid)")
	stopped(t, box)
	if _, err := d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Log("after its Docker died and the Box started again")
	guarded(t, d, key.Task, box)

	web := spec
	web.BoxName = "web"
	upGuarded(t, d, web)
	t.Log("a second named Box")
	out := sh(t, "docker", "exec", "-u", "0", d.name(key.Task, "box-web"), "cat", "/sys/fs/cgroup/work/memory.max")
	if out == "" || out == "max" {
		t.Errorf("the work group of the Box web is limited to %q", out)
	}
}

// stopped waits until the container is no longer running.
func stopped(t *testing.T, name string) {
	t.Helper()
	for range 240 {
		if sh(t, "docker", "inspect", "-f", "{{.State.Running}}", name) == "false" {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("%s still runs a minute after its Docker was killed", name)
}

func TestABoxFromAWarmStateSplitsItsMemoryWhetherItsStateWasSplitOrNot(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	plain := handWarmState(t, cfg.Prefix)
	box := upWarm(t, d, portal, "warmplain", plain)
	t.Log("a state built with no split")
	guarded(t, d, "warmplain", box)

	split := domain.WarmState{Key: "split", Image: cfg.Prefix + "-warm:split", Volume: plain.Volume}
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", split.Image).CombinedOutput() })
	sh(t, "docker", "commit", box, split.Image)
	t.Log("a state built from a Box whose memory was split")
	guarded(t, d, "warmsplit", upWarm(t, d, portal, "warmsplit", split))
}

// groupOf is the memory group of the processes of the Box whose command line pgrep -f matches, one line each.
func groupOf(t *testing.T, box, pattern string) string {
	t.Helper()
	out := sh(t, "docker", "exec", "-u", "0", box, "sh", "-c", `for p in $(pgrep -f "$1"); do [ $p = $$ ] || cat /proc/$p/cgroup; done | sort -u`, "sh", pattern)
	return strings.ReplaceAll(out, "\n", " ")
}

func TestEveryCommandOfTheTaskRunsInWorkAndWhatKeepsTheBoxRunsInSys(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "lands", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	upGuarded(t, d, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"})
	box := d.name(key.Task, string(Box))
	localImage(t, d, key.Task)
	if out, err := inBox(d, key.Task, "docker run -d --name idle --entrypoint /usr/bin/sleep "+boxImage+" 6001 && docker exec -d idle /usr/bin/sleep 6002"); err != nil {
		t.Fatalf("start a nested container: %v: %s", err, out)
	}
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "init", "-q", "/workspace")
	if _, err := d.StartExec(ctx, key.Task, domain.MainBox, "", "sleep 6003", ""); err != nil {
		t.Fatal(err)
	}
	setup, err := d.Setup(ctx, key.Task, domain.MainBox, "cat /proc/self/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	look, err := d.boxScript(ctx, box, "cat /proc/self/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	moved := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", IntoWork+"; cat /proc/self/cgroup")
	for _, c := range []struct{ what, got, want string }{
		{"a nested container", groupOf(t, box, "^/usr/bin/[s]leep 6001$"), "0::/work"},
		{"a docker exec into it", groupOf(t, box, "^/usr/bin/[s]leep 6002$"), "0::/work"},
		{"a box_exec command", groupOf(t, box, "^[s]leep 6003$"), "0::/work"},
		{"the wrapper that writes a box_exec's code", groupOf(t, box, "[s]leep 6003 /"), "0::/sys"},
		{"the setup line", strings.TrimSpace(setup), "0::/work"},
		{"a person's shell and the checkout in the Box", moved, "0::/work"},
		{"the look at an exec", look, "0::/sys"},
		{"dockerd", groupOf(t, box, "^[d]ockerd "), "0::/sys"},
		{"containerd and the nested container's shim", groupOf(t, box, "[c]ontainerd"), "0::/sys"},
		{"sshd", groupOf(t, box, "^sshd: /usr/sbin/[s]shd "), "0::/sys"},
	} {
		if c.got != c.want {
			t.Errorf("%s runs in %q, want %q", c.what, c.got, c.want)
		}
	}
}

// boxGroup is the Box's memory group on the host, read from its first process, which the split puts in sys.
func boxGroup(t *testing.T, box string) string {
	t.Helper()
	pid := sh(t, "docker", "inspect", "-f", "{{.State.Pid}}", box)
	out, err := exec.Command("cat", "/proc/"+pid+"/cgroup").CombinedOutput()
	if err != nil {
		t.Fatalf("read the group of %s: %v: %s", box, err, out)
	}
	_, path, _ := strings.Cut(strings.TrimSpace(string(out)), "::")
	return "/sys/fs/cgroup" + strings.TrimSuffix(path, "/sys")
}

func TestACommandCannotLeaveWorkAndAProcessOutsideItStillDiesAtTheBoxsLimit(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "leaver", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	box := d.name(key.Task, string(Box))
	keepWhatEndedTheBox(t, box)
	if err := d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Note: limitedTo1G(t, box, &notes{})}); err != nil {
		t.Fatal(err)
	}
	n, err := d.StartExec(ctx, key.Task, domain.MainBox, "", `m=/proc/$(cat /run/user/`+DefaultBoxUID+`/docker.pid)/root/sys/fs/cgroup
for f in cgroup.procs sys/cgroup.procs; do echo $$ 2>/dev/null >$m/$f && echo "moved by $f" || echo "refused $f"; done
echo max 2>/dev/null >$m/work/memory.max && echo "raised work's limit" || echo "refused work/memory.max"
tail -n 1 /proc/self/cgroup`, "")
	if err != nil {
		t.Fatal(err)
	}
	execEnd(t, d, key.Task, n)
	want := "refused cgroup.procs\nrefused sys/cgroup.procs\nrefused work/memory.max\n0::/work"
	if got := strings.TrimSpace(logged("exec", "-u", DefaultBoxUID, box, "cat", execBase(domain.MainBox, n)+".log")); got != want {
		t.Errorf("a command that tries to leave work printed:\n%s\nwant:\n%s", got, want)
	}

	panelDiesBeforeDocker(t, box)
	group := boxGroup(t, box)
	before := others(t, d, key.Task)
	eatCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(eatCtx, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "tail -n 1 /proc/self/cgroup; exec tail /dev/zero").CombinedOutput()
	t.Logf("a process in sys ate the Box's memory: %v; the Box runs: %s", err, sh(t, "docker", "inspect", "-f", "{{.State.Running}}", box))
	if err == nil || eatCtx.Err() != nil || !strings.HasPrefix(string(out), "0::/sys") {
		t.Errorf("the eater in sys ended %v, context %v, and printed %q, want it killed in sys", err, eatCtx.Err(), out)
	}
	if got, err := exec.Command("cat", group+"/memory.max").CombinedOutput(); err != nil || strings.TrimSpace(string(got)) != strconv.Itoa(1<<30) {
		t.Errorf("the Box's limit on the host is %q, %v, want %d as before", got, err, 1<<30)
	}
	if after := others(t, d, key.Task); !equal(before, after) {
		t.Errorf("the task's other containers changed: %v then %v", before, after)
	}
}

func panelDiesBeforeDocker(t *testing.T, box string) {
	t.Helper()
	out := sh(t, "docker", "exec", "-u", "0", box, "sh", "-c", `for p in /proc/[0-9]*; do
	a=$(cat $p/oom_score_adj 2>/dev/null) && awk -v a=$a '/^Name:/ {n=$2} /^(VmRSS|VmPTE):/ {m+=$2} END {if (m) printf "%d %s\n", m + a*1048576/1000, n}' $p/status 2>/dev/null
done | sort -rn`)
	t.Logf("the Box's processes by the kernel's oom_badness under a 1 GiB limit, the first to be killed on top:\n%s", out)
	top, _, _ := strings.Cut(out, "\n")
	if _, next, _ := strings.Cut(top, " "); next != "tint2" && next != "idesk" {
		t.Errorf("with no eater the kernel would kill %s first, want the desktop's panel or icons, as the Box ends with its Docker", next)
	}
}

// others are the ids of the task's running containers other than its Box.
func others(t *testing.T, d *Docker, task domain.TaskID) map[Part]string {
	t.Helper()
	cs, err := d.taskContainers(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	got := map[Part]string{}
	for _, c := range cs {
		if !isBox(c.Part) && c.Running {
			got[c.Part] = sh(t, "docker", "inspect", "-f", "{{.Id}}", c.Name)
		}
	}
	return got
}

func TestABoxWhoseMemoryCannotBeSplitStartsAsBeforeAndItsRowSaysWhy(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	for _, c := range []struct {
		task    domain.TaskID
		breakIt string
		want    string
	}{
		{
			"small", "docker update --memory 768m --memory-swap 768m BOX",
			"memory guard: off on this host, as the Box's limit of 768 MiB is under 1.0 GiB",
		},
		{
			"noexec", "docker exec -u " + DefaultBoxUID + " BOX ln -sf /nowhere/ok /run/user/" + DefaultBoxUID + "/memory-guard-ok",
			"memory guard: off on this host, as docker exec failed once the Box's memory was split, so the split was taken down",
		},
		{
			"oldimage", "docker exec -u 0 BOX sed -i /cgroup2/d /usr/local/bin/box-entry.sh",
			"memory guard: off on this host, as the Box image is older than the memory guard",
		},
	} {
		t.Run(string(c.task), func(t *testing.T) {
			t.Parallel()
			startsUnsplit(t, d, portal, c.task, c.breakIt, c.want)
		})
	}
}

// startsUnsplit brings up the Box of task, runs breakIt once the Box has started, and checks the Box comes up with
// its row starting want and its commands in the Box's own group.
func startsUnsplit(t *testing.T, d *Docker, portal string, task domain.TaskID, breakIt, want string) {
	t.Helper()
	key := Key{Task: task, Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	box := d.name(key.Task, string(Box))
	n := &notes{}
	note := func(phase, detail string) {
		if phase == domain.PhaseStarted {
			readyInside(t, box)
			sh(t, "sh", "-c", strings.ReplaceAll(breakIt, "BOX", box))
		}
		n.note(phase, detail)
	}
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Note: note}); err != nil {
		t.Fatal(err)
	}
	if rows := n.memory(); len(rows) != 1 || !strings.HasPrefix(rows[0], want) {
		t.Errorf("the memory guard rows: %q, want one that starts %q", rows, want)
	}
	unsplit(t, d, key.Task, box)
	if task != "small" {
		return
	}
	if err := d.StopBox(context.Background(), key, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	woke := &notes{}
	if _, err := d.StartBox(context.Background(), key, domain.MainBox, nil, woke.note); err != nil {
		t.Fatal(err)
	}
	if rows := woke.memory(); len(rows) != 1 || !strings.HasPrefix(rows[0], want) {
		t.Errorf("the memory guard rows of a wake: %q, want one that starts %q", rows, want)
	}
	unsplit(t, d, key.Task, box)
}

// unsplit fails the test unless the Box's group is as a Box without the guard has it: no child groups, no controller
// on for children, and the Box's Docker and a command of the desk in the Box's own group.
func unsplit(t *testing.T, d *Docker, task domain.TaskID, box string) {
	t.Helper()
	tree := sh(t, "docker", "exec", "-u", "0", box, "sh", "-c", `find /sys/fs/cgroup -mindepth 1 -type d; echo "controllers [$(cat /sys/fs/cgroup/cgroup.subtree_control)]"; tail -n 1 /proc/$(cat /run/user/`+DefaultBoxUID+`/docker.pid)/cgroup`)
	if tree != "controllers []\n0::/" {
		t.Errorf("the group tree of %s without the guard:\n%s\nwant no child group, no controller and dockerd in 0::/", box, tree)
	}
	if out, err := inBox(d, task, "id -u >/dev/null; tail -n 1 /proc/self/cgroup"); err != nil || out != "0::/" {
		t.Errorf("a command in the Box without the guard: %q, %v", out, err)
	}
}

// readyInside waits until the Box's entry script cleared its runtime files and its Docker answers, so a test may change
// what the guard then reads.
func readyInside(t *testing.T, box string) {
	t.Helper()
	for range 600 {
		if exec.Command("docker", "exec", box, "test", "-S", "/run/user/"+DefaultBoxUID+"/docker.sock").Run() == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("the Docker of %s never answered", box)
}
