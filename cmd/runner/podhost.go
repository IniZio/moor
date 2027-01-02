package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

// podDockerPort is the port the boxhost image's dockerd listens on inside the pod.
const podDockerPort = 2375

// podReadyWait bounds how long an Up or a wake waits for a task's pod to be Ready.
const podReadyWait = 5 * time.Minute

// inPod says a call delegated to a pod's Docker adapter failed there.
func inPod(err error) error {
	if err != nil {
		return fmt.Errorf("in the task's pod: %w", err)
	}
	return nil
}

// errNoWarm is the answer of every warm state call on pods, which keep no warm state.
var errNoWarm = errors.New("kube: pods keep no warm state")

// podDocker is the Docker adapter inside one pod, seen as the runner's host, with the desk calls the sessions use.
type podDocker interface {
	runner.Host
	connect(ctx context.Context, task string) (io.ReadWriteCloser, error)
	attach(ctx context.Context, task string, s wire.Size, argv ...string) (runner.TTY, error)
	clear(ctx context.Context, task string) error
}

// podConn is the Docker adapter of one pod over one port-forward, opened on first use. done closes when the forward ends.
type podConn struct {
	mu   sync.Mutex
	h    podDocker
	stop func()
	done <-chan struct{}
}

func (c *podConn) ended() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// podHost is a Kubernetes namespace seen as one host: each task's Boxes, desk, proxies and relay run in one pod of its
// own, whose dockerd the Docker adapter drives over a port-forward. A desk that works in another task's held Box runs in
// that task's pod. Sleep stops the Box, so its processes are lost, and the last Box to sleep deletes the pod and keeps its
// volume claim.
type podHost struct {
	k      kube.Kube
	prefix string
	pod    kube.PodSpec // Image, Memory, CPU and Storage of every pod
	// open makes the Docker adapter of the dockerd at addr.
	open func(addr string) (podDocker, error)

	mu    sync.Mutex
	conns map[string]*podConn // by the task that owns the pod
	owner map[string]string   // task to the task whose pod it runs in, when not its own
	back  map[string]bool     // tasks whose pod the cluster took and bringBack is making again
	tell  func(f wire.Fence, phase, detail string)
}

func newPodHost(k kube.Kube, prefix string, pod kube.PodSpec, open func(addr string) (podDocker, error)) *podHost {
	return &podHost{k: k, prefix: prefix, pod: pod, open: open, conns: map[string]*podConn{}, owner: map[string]string{}, back: map[string]bool{}}
}

// spec is the pod of the launch f.
func (p *podHost) spec(f wire.Fence) kube.PodSpec {
	s := p.pod
	s.Prefix, s.Task, s.Run, s.Gen = p.prefix, f.Task, strconv.FormatInt(f.Run, 10), strconv.FormatInt(f.Gen, 10)
	return s
}

// route is the task whose pod runs task's parts.
func (p *podHost) route(task string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if o, ok := p.owner[task]; ok {
		return o
	}
	return task
}

func (p *podHost) setOwner(task, owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if task == owner {
		delete(p.owner, task)
		return
	}
	p.owner[task] = owner
}

// docker is the Docker adapter of the pod of owner, over a port-forward opened on first use. A forward that ended fails
// the calls that were using it, and the next call opens a new one.
func (p *podHost) docker(ctx context.Context, owner string) (podDocker, error) {
	p.mu.Lock()
	c := p.conns[owner]
	if c == nil {
		c = &podConn{}
		p.conns[owner] = c
	}
	p.mu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.h != nil && !c.ended() {
		return c.h, nil
	}
	c.h = nil
	name := p.spec(wire.Fence{Task: owner}).Name()
	fw, err := p.k.PortForward(context.WithoutCancel(ctx), name, podDockerPort)
	if err != nil {
		return nil, fmt.Errorf("reach the dockerd of pod %s: %w", name, err)
	}
	h, err := p.open(fmt.Sprintf("tcp://127.0.0.1:%d", fw.Port))
	if err != nil {
		fw.Stop()
		return nil, fmt.Errorf("docker in pod %s: %w", name, err)
	}
	c.h, c.stop, c.done = h, fw.Stop, fw.Done
	return h, nil
}

// drop ends the port-forward to owner's pod.
func (p *podHost) drop(owner string) {
	p.mu.Lock()
	c := p.conns[owner]
	delete(p.conns, owner)
	p.mu.Unlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop != nil {
		c.stop()
	}
}

// podState is a task's pod and volume claim as the cluster shows them.
type podState struct {
	pod, pvc *kube.Object
}

// fence is the launch the pod's labels name, or the claim's when the pod is gone.
func (s podState) fence() (wire.Fence, bool) {
	o := s.pod
	if o == nil {
		o = s.pvc
	}
	if o == nil {
		return wire.Fence{}, false
	}
	run, _ := strconv.ParseInt(o.Labels["moor.run"], 10, 64)
	gen, _ := strconv.ParseInt(o.Labels["moor.gen"], 10, 64)
	return wire.Fence{Task: o.Labels["moor.task"], Run: run, Gen: gen}, true
}

func (s podState) ready() bool { return s.pod != nil && s.pod.Ready }

// podWanted on a claim is up from moor's creation of its pod until moor deletes it; an older runner's claim has none.
const (
	podWanted = "moor.pod"
	podUp     = "up"
	podDown   = "down"
)

// taken says the cluster took a pod moor wants, as a node drain deletes it or a kubelet eviction fails it.
func (s podState) taken() bool {
	return s.pvc != nil && s.pvc.Labels[podWanted] == podUp && (s.pod == nil || s.pod.Phase == "Failed")
}

// states are the pods and claims of the selector by the task they belong to.
func (p *podHost) states(ctx context.Context, selector string) (map[string]podState, []string, error) {
	objs, err := p.k.List(ctx, selector)
	if err != nil {
		return nil, nil, fmt.Errorf("list pods: %w", err)
	}
	out := map[string]podState{}
	var order []string
	for i := range objs {
		o := &objs[i]
		task := o.Labels["moor.task"]
		if task == "" {
			continue
		}
		s, seen := out[task]
		if !seen {
			order = append(order, task)
		}
		switch o.Kind {
		case "Pod":
			s.pod = o
		case "PersistentVolumeClaim":
			s.pvc = o
		}
		out[task] = s
	}
	return out, order, nil
}

func (p *podHost) state(ctx context.Context, task string) (podState, error) {
	all, _, err := p.states(ctx, "moor.product="+p.prefix+",moor.task="+task)
	if err != nil {
		return podState{}, err
	}
	return all[task], nil
}

// ensure creates the claim and the pod of the launch f when they are absent and waits for the pod to be Ready. A pod
// that exists is never written again, even one that is not Ready yet: it may run an older image than this runner's, and
// a changed image restarts its container mid start. A newer launch only relabels what exists. A launch older than the
// one the labels name is refused.
func (p *podHost) ensure(ctx context.Context, f wire.Fence) error {
	st, err := p.state(ctx, f.Task)
	if err != nil {
		return err
	}
	if have, ok := st.fence(); ok && keyOf(have).Newer(keyOf(f)) {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the host runs a newer launch of this task"}
	}
	s := p.spec(f)
	if err := p.put(ctx, "pvc", st.pvc, s, kube.BoxPVC(s)); err != nil {
		return fmt.Errorf("the volume claim: %w", err)
	}
	if err := p.put(ctx, "pod", st.pod, s, kube.BoxPod(s)); err != nil {
		return fmt.Errorf("the pod: %w", err)
	}
	if st.pod == nil && (st.pvc == nil || st.pvc.Labels[podWanted] != podUp) {
		if err := p.k.Label(ctx, "pvc", s.Name(), map[string]string{podWanted: podUp}); err != nil {
			return fmt.Errorf("mark the claim: %w", err)
		}
	}
	if err := p.k.WaitReady(ctx, s.Name(), podReadyWait); err != nil {
		return fmt.Errorf("wait for pod %s: %w", s.Name(), err)
	}
	return nil
}

// put creates the object of manifest when have is nil, and otherwise only relabels have when it names another launch.
func (p *podHost) put(ctx context.Context, kind string, have *kube.Object, s kube.PodSpec, manifest []byte) error {
	if have == nil {
		if err := p.k.Create(ctx, manifest); err != nil {
			return fmt.Errorf("create: %w", err)
		}
		return nil
	}
	if have.Labels["moor.run"] == s.Run && have.Labels["moor.gen"] == s.Gen {
		return nil
	}
	if err := p.k.Label(ctx, kind, have.Name, map[string]string{"moor.run": s.Run, "moor.gen": s.Gen}); err != nil {
		return fmt.Errorf("relabel: %w", err)
	}
	return nil
}

// Up brings the task's pod up and then its parts in it. A launch in a held Box runs in that Box's pod, which must be up.
func (p *podHost) Up(ctx context.Context, b runner.Box) error {
	owner := b.Fence.Task
	if b.In != "" {
		owner = b.In
	} else if err := p.ensure(ctx, b.Fence); err != nil {
		return fmt.Errorf("up: %w", err)
	}
	p.setOwner(b.Fence.Task, owner)
	d, err := p.docker(ctx, owner)
	if err != nil {
		return fmt.Errorf("up: %w", err)
	}
	return inPod(d.Up(ctx, b))
}

// Down removes the task's parts, then its pod and volume claim. A launch in another task's held Box leaves that pod.
func (p *podHost) Down(ctx context.Context, f wire.Fence) error {
	if owner := p.route(f.Task); owner != f.Task {
		if err := p.downIn(ctx, owner, f); err != nil {
			return err
		}
		p.setOwner(f.Task, f.Task)
		return nil
	}
	st, err := p.state(ctx, f.Task)
	if err != nil {
		return fmt.Errorf("down: %w", err)
	}
	if st.ready() {
		if err := p.downIn(ctx, f.Task, f); err != nil {
			return err
		}
	}
	p.drop(f.Task)
	name := p.spec(f).Name()
	if st.pvc != nil {
		if err := p.markDown(ctx, name); err != nil {
			return fmt.Errorf("down: %w", err)
		}
	}
	if err := p.k.Delete(ctx, "pod", name); err != nil {
		return fmt.Errorf("down: %w", err)
	}
	if err := p.k.Delete(ctx, "pvc", name); err != nil {
		return fmt.Errorf("down: %w", err)
	}
	return nil
}

// downIn removes the parts of f from the pod of owner.
func (p *podHost) downIn(ctx context.Context, owner string, f wire.Fence) error {
	d, err := p.docker(ctx, owner)
	if err != nil {
		return fmt.Errorf("down: %w", err)
	}
	return inPod(d.Down(ctx, f))
}

// StopBox stops the Box in its pod, which stays. A Box whose pod is gone is left as it is.
func (p *podHost) StopBox(ctx context.Context, f wire.Fence, name domain.BoxName) error {
	owner := p.route(f.Task)
	st, err := p.state(ctx, owner)
	if err != nil {
		return fmt.Errorf("stop the Box: %w", err)
	}
	if st.pod == nil {
		return nil
	}
	d, err := p.docker(ctx, owner)
	if err != nil {
		return fmt.Errorf("stop the Box: %w", err)
	}
	return inPod(d.StopBox(ctx, f, name))
}

// SleepBox stops the Box in its pod, so its processes end and it holds no memory or swap. The last Box of the pod to
// stop deletes the pod, keeping the volume claim, and the desk's processes end too. A pod already gone is asleep.
func (p *podHost) SleepBox(ctx context.Context, f wire.Fence, name domain.BoxName) (runner.Slept, error) {
	owner := p.route(f.Task)
	st, err := p.state(ctx, owner)
	if err != nil {
		return runner.Slept{}, fmt.Errorf("sleep the Box: %w", err)
	}
	if st.pod == nil {
		return runner.Slept{}, nil
	}
	if st.ready() {
		if others, err := p.stopIn(ctx, owner, f, name); err != nil || others {
			return runner.Slept{}, err
		}
	}
	p.drop(owner)
	pod := p.spec(wire.Fence{Task: owner}).Name()
	if err := p.markDown(ctx, pod); err != nil {
		return runner.Slept{}, fmt.Errorf("sleep the Box: %w", err)
	}
	if err := p.k.Delete(ctx, "pod", pod); err != nil {
		return runner.Slept{}, fmt.Errorf("sleep the Box: %w", err)
	}
	return runner.Slept{}, nil
}

func (p *podHost) markDown(ctx context.Context, name string) error {
	if err := p.k.Label(ctx, "pvc", name, map[string]string{podWanted: podDown}); err != nil {
		return fmt.Errorf("mark the claim: %w", err)
	}
	return nil
}

// stopIn stops the Box in owner's pod and says whether another Box still runs there.
func (p *podHost) stopIn(ctx context.Context, owner string, f wire.Fence, name domain.BoxName) (bool, error) {
	d, err := p.docker(ctx, owner)
	if err != nil {
		return false, fmt.Errorf("sleep the Box: %w", err)
	}
	if err := d.StopBox(ctx, f, name); err != nil {
		return false, inPod(err)
	}
	held, err := d.List(ctx)
	if err != nil {
		return false, fmt.Errorf("sleep the Box: %w", inPod(err))
	}
	return boxRuns(held), nil
}

// boxRuns says a Box of any task in held is running or paused.
func boxRuns(held []runner.Held) bool {
	for _, h := range held {
		for _, part := range h.Parts {
			if _, isBox := domain.BoxOfPart(part.Name); isBox && (part.State == "running" || part.State == "paused") {
				return true
			}
		}
	}
	return false
}

// StartBox creates the pod again from its kept volume claim when a sleep deleted it, or waits for a pod that is not
// Ready yet, then starts the Box in it. A pod created or waited for starts the task's other parts as they were too, as a revive does: its desk and proxies, or the proxy
// and relay of a held Box, which has no desk.
func (p *podHost) StartBox(ctx context.Context, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost, note func(phase, detail string)) (domain.BoxStart, error) {
	var none domain.BoxStart
	owner := p.route(f.Task)
	applied, err := p.reapply(ctx, owner, f)
	if err != nil {
		return none, fmt.Errorf("start the Box: %w", err)
	}
	d, err := p.docker(ctx, owner)
	if err != nil {
		return none, fmt.Errorf("start the Box: %w", err)
	}
	v, err := d.StartBox(ctx, f, name, hosts, note)
	if err != nil || !applied {
		return v, inPod(err)
	}
	if err := p.revive(ctx, d, f, name, hosts); err != nil {
		return v, fmt.Errorf("start the Box: %w", inPod(err))
	}
	return v, nil
}

// reapply brings up the pod of f's task when it is not Ready, through ensure, and says whether it did. A launch in
// another task's held Box brings up no pod.
func (p *podHost) reapply(ctx context.Context, owner string, f wire.Fence) (bool, error) {
	if owner != f.Task {
		return false, nil
	}
	st, err := p.state(ctx, owner)
	if err != nil || st.ready() {
		return false, err
	}
	return true, p.ensure(ctx, f)
}

// revive starts the parts of f's task other than its Boxes as they were, through the Docker adapter's revive: the desk's
// parts when the task has a desk, else the held Box's proxy and relay. A task the pod does not hold is left alone.
func (p *podHost) revive(ctx context.Context, d podDocker, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost) error {
	held, err := d.List(ctx)
	if err != nil {
		return fmt.Errorf("list: %w", err)
	}
	i := slices.IndexFunc(held, func(h runner.Held) bool { return h.Fence.Task == f.Task })
	if i < 0 {
		return nil
	}
	hasDesk := slices.ContainsFunc(held[i].Parts, func(part runner.Part) bool { return part.Name == string(docker.Desk) && part.State != runner.Missing })
	b := runner.Box{Fence: f, Name: domain.BoxName(name.Field()), EtcHosts: hosts, Revive: true, NoBox: hasDesk, Held: !hasDesk}
	if err := d.Up(ctx, b); err != nil {
		return fmt.Errorf("revive: %w", err)
	}
	return nil
}

// List is every task the pods hold. A Ready pod gives its Docker's tasks, and a claim whose pod is gone or not Ready, or
// a Ready pod whose Docker holds nothing of its own task, gives its launch with every part missing, so Down still finds it.
func (p *podHost) List(ctx context.Context) ([]runner.Held, error) {
	all, order, err := p.states(ctx, "moor.product="+p.prefix)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}
	var out []runner.Held
	for _, task := range order {
		st := all[task]
		if st.taken() {
			p.bringBack(st)
		}
		if p.bringing(task) {
			out = append(out, st.listed(partRestarting))
			continue
		}
		if !st.ready() {
			out = append(out, st.asleep())
			continue
		}
		held, err := p.listPod(ctx, task)
		if err != nil {
			return nil, err
		}
		out = append(out, held...)
		if !slices.ContainsFunc(held, func(h runner.Held) bool { return h.Fence.Task == task }) {
			out = append(out, st.asleep())
		}
	}
	return out, nil
}

// asleep is the launch the pod or claim names, every part missing.
func (s podState) asleep() runner.Held { return s.listed(runner.Missing) }

// partRestarting is Docker's word for a part on its way back, on which no tick of the portal acts.
const partRestarting = "restarting"

func (s podState) listed(state string) runner.Held {
	f, _ := s.fence()
	h := runner.Held{Fence: f}
	for _, part := range (docker.Task{Key: keyOf(f)}).Missing() {
		h.Parts = append(h.Parts, runner.Part{Name: string(part), State: state})
	}
	return h
}

// TellNotes gives the host the runner's way to tell a note of a launch outside any call.
func (p *podHost) TellNotes(tell func(f wire.Fence, phase, detail string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tell = tell
}

func (p *podHost) bringing(task string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.back[task]
}

// bringBack runs recreate once at a time per task; List shows its parts restarting meanwhile, so no tick fails it.
func (p *podHost) bringBack(st podState) {
	f, _ := st.fence()
	p.mu.Lock()
	if p.back[f.Task] {
		p.mu.Unlock()
		return
	}
	p.back[f.Task] = true
	p.mu.Unlock()
	go func() {
		defer func() {
			p.mu.Lock()
			delete(p.back, f.Task)
			p.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*podReadyWait)
		defer cancel()
		if err := p.recreate(ctx, st, f); err != nil {
			slog.Warn("a pod the cluster took was not made again", "task", f.Task, "err", err)
		}
	}()
}

// recreate makes the pod again and starts a held Box's parts as a wake does; a desk is left to the portal's revive.
func (p *podHost) recreate(ctx context.Context, st podState, f wire.Fence) error {
	p.drop(f.Task)
	if st.pod != nil {
		if err := p.k.Delete(ctx, "pod", st.pod.Name); err != nil {
			return fmt.Errorf("delete the failed pod: %w", err)
		}
	}
	if err := p.ensure(ctx, f); err != nil {
		return err
	}
	if detail, ok := p.woke(ctx, p.spec(f).Name()); ok {
		p.mu.Lock()
		tell := p.tell
		p.mu.Unlock()
		if tell != nil {
			tell(f, domain.PhaseMoved, detail)
		}
	}
	d, err := p.docker(ctx, f.Task)
	if err != nil {
		return err
	}
	held, err := d.List(ctx)
	if err != nil {
		return fmt.Errorf("list: %w", inPod(err))
	}
	if slices.ContainsFunc(held, func(h runner.Held) bool {
		return h.Fence.Task == f.Task && slices.ContainsFunc(h.Parts, func(part runner.Part) bool { return part.Name == string(docker.Desk) })
	}) {
		return nil
	}
	return inPod(p.revive(ctx, d, f, domain.MainBox, nil))
}

const wakeFile = "/var/lib/moor/wake.json"

// woke is the PhaseMoved detail from the wake file moor-vmhost writes; a boxhost pod writes none and keeps no process.
func (p *podHost) woke(ctx context.Context, name string) (string, bool) {
	out, err := p.k.Exec(ctx, name, "cat", wakeFile)
	if err != nil {
		if strings.Contains(err.Error(), "No such file") {
			return domain.MovedDetail(false, ""), true
		}
		slog.Warn("the wake file was not read", "pod", name, "err", err)
		return "", false
	}
	var w struct {
		Restored bool   `json:"restored"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(out), &w); err != nil {
		slog.Warn("the wake file was not read", "pod", name, "err", err)
		return "", false
	}
	return domain.MovedDetail(w.Restored, w.Reason), true
}

// listPod is the tasks the Docker of owner's pod holds, each then routed to that pod.
func (p *podHost) listPod(ctx context.Context, owner string) ([]runner.Held, error) {
	d, err := p.docker(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}
	held, err := d.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list pod of %s: %w", owner, err)
	}
	for _, h := range held {
		p.setOwner(h.Fence.Task, owner)
	}
	return held, nil
}
