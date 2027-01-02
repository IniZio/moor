package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// podKubectl is a kubectl stand-in that notes each call in dir/log: the kind it created, applied, patched or replaced,
// a relabel, a wait, a forward and a deletion. A create fails as AlreadyExists when dir/exists exists. Its get prints dir/objects.json and its port-forward forwards port 43211, ending at once when dir/dies exists.
const podKubectl = `#!/bin/sh
d=$(dirname "$0")
case "$*" in
*" create -f -"*|*" apply "*|*" patch "*|*" replace "*) in=$(cat); echo "$3 $(printf '%s\n' "$in" | grep -m1 '"kind"' | tr -d ' ",' | cut -d: -f2)" >> "$d/log"
  if [ -e "$d/exists" ]; then echo 'Error from server (AlreadyExists): pods "moor-t1" already exists' >&2; exit 1; fi ;;
*" label "*) shift 4; echo "label $*" >> "$d/log" ;;
*" get pods,pvc "*) cat "$d/objects.json" ;;
*" wait "*) echo wait >> "$d/log" ;;
*" exec "*) echo "exec $4" >> "$d/log"; cat "$d/wake.json" ;;
*" port-forward "*) echo forward >> "$d/log"; echo 'Forwarding from 127.0.0.1:43211 -> 2375'; [ -e "$d/dies" ] && exit 1; exec sleep 30 ;;
*" delete "*) echo "delete $4 $5" >> "$d/log" ;;
esac
`

// podFake is a podHost over a fake kubectl, whose pods' Docker adapters note their calls in the same log.
type podFake struct {
	p    *podHost
	dir  string
	held []runner.Held // what the pod's Docker lists; a stop or start changes its Box's state
}

func newPodFake(t *testing.T, objects string) *podFake {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(bin, []byte(podKubectl), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "objects.json"), []byte(objects), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &podFake{dir: dir}
	open := func(addr string) (podDocker, error) { return &fakePod{f: f, addr: addr}, nil }
	f.p = newPodHost(kube.Kube{Namespace: "moor-boxes", Kubectl: bin}, "moor", kube.PodSpec{Image: "boxhost"}, open)
	return f
}

func (f *podFake) note(line string) {
	w, err := os.OpenFile(filepath.Join(f.dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer func() { _ = w.Close() }()
	_, _ = io.WriteString(w, line+"\n")
}

func (f *podFake) log(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, "log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

type fakePod struct {
	runner.Host
	f    *podFake
	addr string
}

func (d *fakePod) Up(_ context.Context, b runner.Box) error {
	switch {
	case b.Revive && b.NoBox:
		d.f.note("docker revive " + b.Fence.Task + " desk")
	case b.Revive && b.Held:
		d.f.note("docker revive " + b.Fence.Task + " held " + string(b.Name))
	default:
		d.f.note("docker up " + d.addr + " " + b.Fence.Task)
	}
	return nil
}

// setBox gives the Box name of task the state.
func (f *podFake) setBox(task string, name domain.BoxName, state string) {
	for i := range f.held {
		for j := range f.held[i].Parts {
			if f.held[i].Fence.Task == task && f.held[i].Parts[j].Name == name.Part() {
				f.held[i].Parts[j].State = state
			}
		}
	}
}

func (d *fakePod) Down(_ context.Context, f wire.Fence) error {
	d.f.note("docker down " + f.Task)
	return nil
}

func (d *fakePod) StopBox(_ context.Context, f wire.Fence, name domain.BoxName) error {
	d.f.note("docker stop " + f.Task)
	d.f.setBox(f.Task, name, "exited")
	return nil
}

func (d *fakePod) StartBox(_ context.Context, f wire.Fence, name domain.BoxName, _ []wire.EtcHost, _ func(string, string)) (domain.BoxStart, error) {
	d.f.note("docker start " + f.Task)
	d.f.setBox(f.Task, name, "running")
	return domain.BoxStartedFromStop, nil
}

func (d *fakePod) List(context.Context) ([]runner.Held, error) {
	return d.f.held, nil
}

// heldParts is a task of launch 2.1 with the parts named, each in its state: name, state, name, state...
func heldParts(task string, nameState ...string) runner.Held {
	h := runner.Held{Fence: wire.Fence{Task: task, Run: 2, Gen: 1}}
	for i := 0; i+1 < len(nameState); i += 2 {
		h.Parts = append(h.Parts, runner.Part{Name: nameState[i], State: nameState[i+1]})
	}
	return h
}

func (d *fakePod) connect(context.Context, string) (io.ReadWriteCloser, error) { return nil, nil }
func (d *fakePod) attach(context.Context, string, wire.Size, ...string) (runner.TTY, error) {
	return nil, nil
}
func (d *fakePod) clear(context.Context, string) error { return nil }

func podObjects(items ...string) string { return `{"items":[` + strings.Join(items, ",") + "]}" }

func podItem(kind, task, run, gen string, ready bool) string {
	status := `"status":{"phase":"Bound"}`
	if kind == "Pod" {
		cond := "False"
		if ready {
			cond = "True"
		}
		status = `"status":{"phase":"Running","conditions":[{"type":"Ready","status":"` + cond + `"}]}`
	}
	return `{"kind":"` + kind + `","metadata":{"name":"moor-` + task + `","labels":{"moor.product":"moor","moor.task":"` + task +
		`","moor.run":"` + run + `","moor.gen":"` + gen + `"}},` + status + "}"
}

func TestPodHostUpCreatesClaimPodThenDocker(t *testing.T) {
	f := newPodFake(t, podObjects())
	if err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 2, Gen: 1}}); err != nil {
		t.Fatal(err)
	}
	want := "create PersistentVolumeClaim\ncreate Pod\nlabel pvc moor-t1 moor.pod=up\nwait\nforward\ndocker up tcp://127.0.0.1:43211 t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostUpRefusesOlderFence(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "5", "2", true), podItem("PersistentVolumeClaim", "t1", "5", "2", false)))
	err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 9, Gen: 1}})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeRefused {
		t.Fatalf("err %v, want refused", err)
	}
	if got := f.log(t); got != "" {
		t.Fatalf("an older launch made calls:\n%s", got)
	}
}

func TestPodHostSleepDeletesPodKeepsClaim(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.held = []runner.Held{heldParts("t1", "box", "running", "desk", "running")}
	slept, err := f.p.SleepBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox)
	if err != nil {
		t.Fatal(err)
	}
	if slept != (runner.Slept{}) {
		t.Fatalf("slept %+v, want nothing held", slept)
	}
	want := "forward\ndocker stop t1\nlabel pvc moor-t1 moor.pod=down\ndelete pod moor-t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostSleepKeepsPodWhileAnotherBoxRuns(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	other := domain.BoxName("web")
	f.held = []runner.Held{heldParts("t1", "box", "running", other.Part(), "running", "desk", "running")}
	fence := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	if _, err := f.p.SleepBox(context.Background(), fence, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	if want := "forward\ndocker stop t1\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
	if _, err := f.p.SleepBox(context.Background(), fence, other); err != nil {
		t.Fatal(err)
	}
	if want := "forward\ndocker stop t1\ndocker stop t1\nlabel pvc moor-t1 moor.pod=down\ndelete pod moor-t1\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
}

func TestPodHostStartRevivesHeldBoxParts(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.held = []runner.Held{heldParts("t1", "boxproxy", "exited", "relay", "exited", "box", "exited")}
	if _, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	want := "create Pod\nlabel pvc moor-t1 moor.pod=up\nwait\nforward\ndocker start t1\ndocker revive t1 held \n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostStartInReadyPodRevivesNothing(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.held = []runner.Held{heldParts("t1", "box", "exited", "desk", "running")}
	if _, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	if want := "forward\ndocker start t1\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
}

func TestPodHostDeadForwardIsOpenedAgain(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := os.WriteFile(filepath.Join(f.dir, "dies"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fence := wire.Fence{Task: "t1", Run: 2, Gen: 1}
	if err := f.p.StopBox(context.Background(), fence, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	f.p.mu.Lock()
	done := f.p.conns["t1"].done
	f.p.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the forward did not end")
	}
	if err := f.p.StopBox(context.Background(), fence, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	if want := "forward\ndocker stop t1\nforward\ndocker stop t1\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
}

func TestPodHostStartCreatesMissingPod(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.held = []runner.Held{heldParts("t1", "boxproxy", "exited", "relay", "exited", "box", "exited", "deskproxy", "exited", "desk", "exited")}
	started, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if started != domain.BoxStartedFromStop {
		t.Fatalf("started %v", started)
	}
	want := "create Pod\nlabel pvc moor-t1 moor.pod=up\nwait\nforward\ndocker start t1\ndocker revive t1 desk\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostDownDeletesPodAndClaim(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := f.p.Down(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}); err != nil {
		t.Fatal(err)
	}
	want := "forward\ndocker down t1\nlabel pvc moor-t1 moor.pod=down\ndelete pod moor-t1\ndelete pvc moor-t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostListLoneClaimIsHeldWithMissingParts(t *testing.T) {
	f := newPodFake(t, podObjects(
		podItem("PersistentVolumeClaim", "t1", "3", "2", false),
		podItem("Pod", "t2", "1", "1", true), podItem("PersistentVolumeClaim", "t2", "1", "1", false),
	))
	inPod := runner.Held{Fence: wire.Fence{Task: "t2", Run: 1, Gen: 1}, Parts: []runner.Part{{Name: "desk", State: "running"}}}
	f.held = []runner.Held{inPod}
	held, err := f.p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 {
		t.Fatalf("held %+v, want the lone claim and the pod's task", held)
	}
	lone := held[0]
	if lone.Fence != (wire.Fence{Task: "t1", Run: 3, Gen: 2}) {
		t.Fatalf("fence %+v, want the claim's", lone.Fence)
	}
	if len(lone.Parts) == 0 {
		t.Fatal("a lone claim has no parts")
	}
	for _, p := range lone.Parts {
		if p.State != runner.Missing {
			t.Fatalf("part %+v, want missing", p)
		}
	}
	if held[1].Fence != inPod.Fence {
		t.Fatalf("held %+v, want the pod's task", held[1])
	}
}

func TestPodHostListEmptyReadyPodIsHeldWithMissingParts(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "3", "2", true), podItem("PersistentVolumeClaim", "t1", "3", "2", false)))
	held, err := f.p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Fence != (wire.Fence{Task: "t1", Run: 3, Gen: 2}) {
		t.Fatalf("held %+v, want the pod's launch", held)
	}
	if len(held[0].Parts) == 0 {
		t.Fatal("an empty pod has no parts")
	}
	for _, p := range held[0].Parts {
		if p.State != runner.Missing {
			t.Fatalf("part %+v, want missing", p)
		}
	}
	if err := f.p.Down(context.Background(), held[0].Fence); err != nil {
		t.Fatal(err)
	}
	if got := f.log(t); !strings.HasSuffix(got, "delete pod moor-t1\ndelete pvc moor-t1\n") {
		t.Fatalf("calls\n%s\nwant the pod and claim deleted", got)
	}
}

func TestPodHostProviderFlags(t *testing.T) {
	base := []string{"-portal", "wss://p/runner/link", "-id", "r1", "-key", "k"}
	build := func(t *testing.T, extra ...string) runner.Host {
		t.Helper()
		o, err := parse(append(append([]string{}, base...), extra...))
		if err != nil {
			t.Fatal(err)
		}
		h, _, err := o.host(nil)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if _, ok := build(t).(host); !ok {
		t.Fatal("no -provider is not the Docker host")
	}
	if _, ok := build(t, "-provider", "docker").(host); !ok {
		t.Fatal("-provider docker is not the Docker host")
	}
	if _, ok := build(t, "-provider", "docker", "-keep-old-images").(keepingImages); !ok {
		t.Fatal("-keep-old-images is not the image-keeping Docker host")
	}
	if _, ok := build(t, "-provider", "kube", "-boxhost-image", "boxhost").(*podHost); !ok {
		t.Fatal("-provider kube is not the pod host")
	}
	if _, err := parse(append(append([]string{}, base...), "-provider", "kube")); err == nil {
		t.Fatal("-provider kube without -boxhost-image parsed")
	}
	checkVMShapeFlags(t, base, build)
	if _, err := parse(append(append([]string{}, base...), "-provider", "vm")); err == nil {
		t.Fatal("-provider vm parsed")
	}
}

func checkVMShapeFlags(t *testing.T, base []string, build func(*testing.T, ...string) runner.Host) {
	t.Helper()
	if o, err := parse(append(append([]string{}, base...), "-provider", "kube", "-pod-shape", "vm", "-vmhost-image", "vmhost:1")); err != nil {
		t.Fatal(err)
	} else if o.pod.Shape != "vm" || o.pod.Image != "vmhost:1" {
		t.Fatalf("vm pod %+v", o.pod)
	}
	if _, ok := build(t, "-provider", "kube", "-pod-shape", "vm", "-vmhost-image", "vmhost:1").(*podHost); !ok {
		t.Fatal("-pod-shape vm is not the pod host")
	}
	if _, err := parse(append(append([]string{}, base...), "-provider", "kube", "-pod-shape", "vm")); err == nil {
		t.Fatal("-pod-shape vm without -vmhost-image parsed")
	}
	if _, err := parse(append(append([]string{}, base...), "-provider", "kube", "-pod-shape", "nope", "-boxhost-image", "b")); err == nil {
		t.Fatal("-pod-shape nope parsed")
	}
}

func TestATaskPodsBoxAsksForNoKVMInEitherShape(t *testing.T) {
	base := []string{"-portal", "wss://p/runner/link", "-id", "m-1", "-key", "k", "-provider", "kube"}
	for _, shape := range [][]string{{"-boxhost-image", "b"}, {"-pod-shape", "vm", "-vmhost-image", "vmhost:1"}} {
		o, err := parse(append(append([]string{}, base...), shape...))
		if err != nil {
			t.Fatal(err)
		}
		// A guest without nested virtualisation has no /dev/kvm, and a Box that asks for one would not start.
		if c := o.podDocker("tcp://127.0.0.1:1", nil); !c.NoKVM {
			t.Errorf("%v: the Box asks for /dev/kvm", shape)
		}
	}
}

// A runner restarted with a new pod image finds a task's pod still starting. Writing the pod again would change its
// image, and the kubelet would restart the container mid start, so the runner only waits for it.
func TestPodHostUpLeavesExistingPodStarting(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", false), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.p.pod.Image = "boxhost:new"
	if err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 2, Gen: 1}}); err != nil {
		t.Fatal(err)
	}
	if want := "wait\nforward\ndocker up tcp://127.0.0.1:43211 t1\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
}

func TestPodHostStartLeavesExistingPodStarting(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", false), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	f.p.pod.Image = "boxhost:new"
	f.held = []runner.Held{heldParts("t1", "box", "exited", "deskproxy", "exited", "desk", "exited")}
	if _, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	if want := "wait\nforward\ndocker start t1\ndocker revive t1 desk\n"; f.log(t) != want {
		t.Fatalf("calls\n%s\nwant\n%s", f.log(t), want)
	}
}

// A newer launch in a pod that is up names itself on the claim and pod by their labels only, so a later older launch is
// still refused, and the pod's container keeps running.
func TestPodHostUpNewerLaunchRelabelsExistingPod(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 3, Gen: 1}}); err != nil {
		t.Fatal(err)
	}
	want := "label pvc moor-t1 moor.gen=1 moor.run=3\nlabel pod moor-t1 moor.gen=1 moor.run=3\nwait\nforward\ndocker up tcp://127.0.0.1:43211 t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

// A pod another call created between the look and the create is left as it is.
func TestPodHostUpCreateRaceLeavesPod(t *testing.T) {
	f := newPodFake(t, podObjects())
	if err := os.WriteFile(filepath.Join(f.dir, "exists"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 2, Gen: 1}}); err != nil {
		t.Fatal(err)
	}
	want := "create PersistentVolumeClaim\ncreate Pod\nlabel pvc moor-t1 moor.pod=up\nwait\nforward\ndocker up tcp://127.0.0.1:43211 t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func wantedClaim(wanted string) string {
	return strings.Replace(podItem("PersistentVolumeClaim", "t1", "2", "1", false), `"moor.task"`, `"moor.pod":"`+wanted+`","moor.task"`, 1)
}

type told struct {
	fence         wire.Fence
	phase, detail string
}

func listTaken(t *testing.T, f *podFake) (runner.Held, told) {
	t.Helper()
	notes := make(chan told, 1)
	f.p.TellNotes(func(fence wire.Fence, phase, detail string) { notes <- told{fence, phase, detail} })
	held, err := f.p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("held %+v, want the taken launch", held)
	}
	select {
	case n := <-notes:
		for f.p.bringing("t1") {
			time.Sleep(10 * time.Millisecond)
		}
		return held[0], n
	case <-time.After(10 * time.Second):
		t.Fatalf("no note; calls\n%s", f.log(t))
	}
	return runner.Held{}, told{}
}

func TestPodHostListMakesAgainAPodTheClusterTook(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if err := os.WriteFile(filepath.Join(f.dir, "wake.json"), []byte(`{"restored":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.held = []runner.Held{heldParts("t1", "boxproxy", "running", "relay", "running", "box", "running")}
	held, n := listTaken(t, f)
	for _, p := range held.Parts {
		if p.State != "restarting" {
			t.Fatalf("part %+v, want restarting while the pod comes back", p)
		}
	}
	if n != (told{wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.PhaseMoved, "processes kept"}) {
		t.Fatalf("told %+v", n)
	}
	want := "create Pod\nwait\nexec moor-t1\nforward\ndocker revive t1 held \n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostTakenPodTellsWhyItsProcessesRestarted(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if err := os.WriteFile(filepath.Join(f.dir, "wake.json"), []byte(`{"restored":false,"reason":"snapshot abandoned for time"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, n := listTaken(t, f); n.detail != "processes restarted: snapshot abandoned for time" {
		t.Fatalf("told %+v", n)
	}
}

func TestPodHostTakenBoxhostPodKeptNoProcess(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if _, n := listTaken(t, f); n.detail != "processes restarted" {
		t.Fatalf("told %+v", n)
	}
}

func TestPodHostTakenTaskPodLeavesItsDeskToTheRevive(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	f.held = []runner.Held{heldParts("t1", "box", "exited", "desk", "exited")}
	listTaken(t, f)
	if got := f.log(t); strings.Contains(got, "revive") {
		t.Fatalf("calls\n%s\nwant the desk left for the portal's revive", got)
	}
}

func TestPodHostListLeavesAPodMoorDeleted(t *testing.T) {
	for _, claim := range []string{wantedClaim("down"), podItem("PersistentVolumeClaim", "t1", "2", "1", false)} {
		f := newPodFake(t, podObjects(claim))
		held, err := f.p.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(held) != 1 || held[0].Parts[0].State != runner.Missing {
			t.Fatalf("held %+v, want asleep", held)
		}
		time.Sleep(50 * time.Millisecond)
		if got := f.log(t); got != "" {
			t.Fatalf("a slept pod made calls\n%s", got)
		}
	}
}

func TestPodHostListMakesAgainAFailedPod(t *testing.T) {
	failed := strings.Replace(podItem("Pod", "t1", "2", "1", false), `"phase":"Running"`, `"phase":"Failed"`, 1)
	f := newPodFake(t, podObjects(failed, wantedClaim("up")))
	listTaken(t, f)
	if got := f.log(t); !strings.HasPrefix(got, "delete pod moor-t1\nwait\n") {
		t.Fatalf("calls\n%s\nwant the failed pod deleted first", got)
	}
}
