package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// podKubectl is a kubectl stand-in that notes each call in dir/log: the kind it applied, a wait, a forward and a
// deletion. Its get prints dir/objects.json and its port-forward forwards port 43211.
const podKubectl = `#!/bin/sh
d=$(dirname "$0")
case "$*" in
*" apply -f -"*) in=$(cat); echo "apply $(printf '%s\n' "$in" | grep -m1 '"kind"' | tr -d ' ",' | cut -d: -f2)" >> "$d/log" ;;
*" get pods,pvc "*) cat "$d/objects.json" ;;
*" wait "*) echo wait >> "$d/log" ;;
*" port-forward "*) echo forward >> "$d/log"; echo 'Forwarding from 127.0.0.1:43211 -> 2375'; exec sleep 30 ;;
*" delete "*) echo "delete $4 $5" >> "$d/log" ;;
esac
`

// podFake is a podHost over a fake kubectl, whose pods' Docker adapters note their calls in the same log.
type podFake struct {
	p    *podHost
	dir  string
	held map[string][]runner.Held // what each pod's Docker lists, by its address's pod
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
	f := &podFake{dir: dir, held: map[string][]runner.Held{}}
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
	d.f.note("docker up " + d.addr + " " + b.Fence.Task)
	return nil
}

func (d *fakePod) Down(_ context.Context, f wire.Fence) error {
	d.f.note("docker down " + f.Task)
	return nil
}

func (d *fakePod) StopBox(_ context.Context, f wire.Fence, _ domain.BoxName) error {
	d.f.note("docker stop " + f.Task)
	return nil
}

func (d *fakePod) StartBox(_ context.Context, f wire.Fence, _ domain.BoxName, _ []wire.EtcHost, _ func(string, string)) (domain.BoxStart, error) {
	d.f.note("docker start " + f.Task)
	return domain.BoxStartedFromStop, nil
}

func (d *fakePod) List(context.Context) ([]runner.Held, error) {
	return d.f.held["t2"], nil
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

func TestPodHostUpAppliesClaimPodThenDocker(t *testing.T) {
	f := newPodFake(t, podObjects())
	if err := f.p.Up(context.Background(), runner.Box{Fence: wire.Fence{Task: "t1", Run: 2, Gen: 1}}); err != nil {
		t.Fatal(err)
	}
	want := "apply PersistentVolumeClaim\napply Pod\nwait\nforward\ndocker up tcp://127.0.0.1:43211 t1\n"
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
	slept, err := f.p.SleepBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox)
	if err != nil {
		t.Fatal(err)
	}
	if slept != (runner.Slept{}) {
		t.Fatalf("slept %+v, want nothing held", slept)
	}
	want := "forward\ndocker stop t1\ndelete pod moor-t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostStartReappliesMissingPod(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	started, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if started != domain.BoxStartedFromStop {
		t.Fatalf("started %v", started)
	}
	want := "apply PersistentVolumeClaim\napply Pod\nwait\nforward\ndocker start t1\n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostDownDeletesPodAndClaim(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "t1", "2", "1", true), podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := f.p.Down(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}); err != nil {
		t.Fatal(err)
	}
	want := "forward\ndocker down t1\ndelete pod moor-t1\ndelete pvc moor-t1\n"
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
	f.held["t2"] = []runner.Held{inPod}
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
	if _, err := parse(append(append([]string{}, base...), "-provider", "vm")); err == nil {
		t.Fatal("-provider vm parsed")
	}
}
