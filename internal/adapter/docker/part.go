package docker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	volWorkspace = "workspace"
	volDesk      = "desk"
	volKeys      = "keys"
	volBoxDocker = "boxdocker"
	volBoxCache  = "boxcache"
	volBoxCA     = "boxca"
	volDeskCA    = "deskca"
	volShare     = "share"
	volSkills    = "skills"
)

var taskVolumes = []string{volWorkspace, volDesk, volKeys, volBoxCA, volDeskCA, volShare, volSkills}

// inVolumes are the volumes of a launch in a held Box: the desk's own. The work tree, keys, share and skills are the Box's.
var inVolumes = []string{volDesk, volDeskCA}

func (s Spec) volumes() []string {
	if s.In != "" {
		return inVolumes
	}
	return taskVolumes
}

type join struct{ net, ip string }

type partPlan struct {
	args []string
	join []join
}

// imageOf is the image the part p is made from.
func imageOf(im Images, p Part) string {
	switch kind(p) {
	case BoxProxy, DeskProxy:
		return im.Proxy
	case Relay:
		return im.Relay
	case Box:
		return im.Box
	case Desk:
		return im.Desk
	}
	return ""
}

func (d *Docker) plan(l layout, p Part) partPlan {
	n := func(what string) string { return d.name(l.spec.Key.Task, what) }
	switch kind(p) {
	case BoxProxy:
		args := append(d.proxyArgs(l, l.boxPass, l.spec.BoxToken, volBoxCA), "-e", "MOOR_REDIRECT_FROM="+l.innerIP(10))
		return partPlan{args: args, join: []join{{n(netInner), l.innerIP(2)}}}
	case Relay:
		return partPlan{args: []string{
			"--network", n(netInner), "--ip", l.innerIP(3),
			"-e", "UP=" + l.innerIP(2) + ":8080", "-e", "UP_PASS=" + l.boxPass,
		}}
	case Box:
		return partPlan{args: d.boxArgs(l)}
	case DeskProxy:
		args := append(d.proxyArgs(l, l.deskPass, l.spec.DeskToken, volDeskCA), "-e", "MOOR_TASK_TOKEN="+l.spec.TaskToken)
		return partPlan{args: args, join: []join{{net: n(netDesk)}}}
	case Desk:
		return partPlan{args: d.deskArgs(l), join: []join{{net: d.name(l.spec.boxSide(), netInner)}}}
	}
	return partPlan{}
}

// proxyArgs start a proxy on the egress network. It writes the certificate its clients trust into the
// volume ca, which its clients mount read-only. The token never reaches the Box or the desk.
func (d *Docker) proxyArgs(l layout, pass, token, ca string) []string {
	return []string{
		"--network", d.name(l.spec.Key.Task, netEgress), "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-e", "MOOR_PROXY_PASS=" + pass, "-e", "MOOR_PORTAL=" + l.spec.Portal, "-e", "MOOR_TASK=" + string(l.spec.Key.Task),
		"-e", "MOOR_TOKEN=" + token, "-v", d.name(l.spec.Key.Task, ca) + ":/ca",
	}
}

// trustArgs mount the proxy's certificate read-only and point the usual tools at it. BOX_TRUST names the variables for
// the scripts of the Box image.
func (d *Docker) trustArgs(l layout, ca string) []string {
	return append([]string{"-v", d.name(l.spec.Key.Task, ca) + ":/ca:ro"}, listedEnv("BOX_TRUST", domain.BoxTrust)...)
}

// boxProxyArgs send a container on the task's inner network through the Box's proxy.
func boxProxyArgs(l layout) []string {
	return listedEnv("BOX_PROXIES", domain.BoxProxyEnv("http://x:"+l.boxPass+"@"+l.innerIP(2)+":8080"))
}

func listedEnv(list string, vars []domain.EnvVar) []string {
	args := []string{"-e", list + "=" + strings.Join(domain.EnvNames(vars), " ")}
	for _, v := range vars {
		args = append(args, "-e", v.Name+"="+v.Value)
	}
	return args
}

// boxOOMScore is above the 200 a systemd user service such as the runner has and cannot lower, so when the machine
// runs out of memory the kernel kills in a Box first. boxCPUShares is a quarter of the default, which every other container keeps.
const (
	boxOOMScore  = "500"
	boxCPUShares = "256"
)

// boxMemory is half the machine's memory: room for an Android build with its emulator on a 30 GB machine, and the
// other half left for everything else, or all but BoxReserve where that is more. A Box gets no swap beyond it.
func (d *Docker) boxMemory(ctx context.Context) (int64, error) {
	out, err := d.run(ctx, "info", "--format", "{{.MemTotal}}")
	if err != nil {
		return 0, err
	}
	total, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || total <= 0 {
		return 0, fmt.Errorf("docker info gives the host's memory as %q, want bytes", strings.TrimSpace(out))
	}
	if r := d.cfg.BoxReserve; r > 0 {
		return max(total-r, total/2), nil
	}
	return total / 2, nil
}

func (d *Docker) boxArgs(l layout) []string {
	n := func(what string) string { return d.name(l.spec.Key.Task, what) }
	name, memory := l.spec.box(), strconv.FormatInt(l.boxMemory, 10)
	var env, names []string
	for _, v := range l.spec.BoxEnv {
		env, names = append(env, "-e", v.Name+"="+v.Value), append(names, v.Name)
	}
	if len(names) > 0 {
		env = append(env, "-e", "BOX_ENV="+strings.Join(names, " "))
	}
	if l.golden != "" {
		env = append(env, "-v", l.golden+":"+goldenDir+":ro")
	}
	args := append(slices.Concat(d.trustArgs(l, volBoxCA), boxProxyArgs(l), env),
		"--hostname", n(name.Part()), "--network", n(netInner), "--ip", l.boxIP, "--network-alias", string(name), "--init",
		"--oom-score-adj", boxOOMScore, "--cpu-shares", boxCPUShares, "--memory", memory, "--memory-swap", memory,
	)
	if !d.cfg.NoKVM {
		args = append(args, "--device", "/dev/kvm")
	}
	return append(append(args, "--device", "/dev/net/tun",
		"--security-opt", "seccomp=unconfined", "--security-opt", "apparmor=unconfined", "--security-opt", "systempaths=unconfined",
		"-e", "DOCKER_TLS_CERTDIR=", "-e", "BOX_DNS="+l.innerIP(3),
		"-v", n(volWorkspace)+":/workspace", "-v", n(volKeys)+":/keys:ro", "-v", n(volShare)+":/share",
		"-v", n(volSkills)+":/skills:ro",
		"-v", l.spec.dockerVolume(n(boxVolume(volBoxDocker, name)))+":/home/rootless/.local/share/docker",
	), d.cacheArgs(l)...)
}

func (d *Docker) cacheArgs(l layout) []string {
	if len(l.spec.boxVolumes()) == 0 {
		return nil
	}
	return []string{"-v", d.name(l.spec.Key.Task, boxVolume(volBoxCache, l.spec.box())) + ":/home/rootless/.cache"}
}

// boxVolume is the name of the volume base of the Box n: base for MainBox, base-NAME for the others.
func boxVolume(base string, n domain.BoxName) string {
	if f := n.Field(); f != "" {
		return base + "-" + f
	}
	return base
}

// ownVolumes are the volumes of the Box n alone.
func ownVolumes(n domain.BoxName) []string {
	return []string{boxVolume(volBoxDocker, n), boxVolume(volBoxCache, n)}
}

func (s Spec) boxVolumes() []string {
	if s.golden != "" || s.Warm != nil || s.Save {
		return nil
	}
	return []string{boxVolume(volBoxCache, s.box())}
}

func (s Spec) dockerVolume(own string) string {
	if s.golden != "" {
		return s.golden
	}
	return own
}

func (d *Docker) deskArgs(l layout) []string {
	n := func(what string) string { return d.name(l.spec.Key.Task, what) }
	b := func(what string) string { return d.name(l.spec.boxSide(), what) }
	proxy := "http://x:" + l.deskPass + "@" + n(string(DeskProxy)) + ":8080"
	return append(append(d.trustArgs(l, volDeskCA), taskArgs(l.spec)...),
		"--hostname", n(string(Desk)), "--network", n(netDesk),
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-e", "HTTPS_PROXY="+proxy, "-e", "HTTP_PROXY="+proxy,
		"-e", "NO_PROXY="+b(string(Box))+","+n(string(DeskProxy))+",localhost,127.0.0.1",
		"-e", "HARNESS_BOX_SSH=rootless@"+b(string(Box)),
		"-e", "GIT_CONFIG_COUNT=2", "-e", "GIT_CONFIG_KEY_0=core.hooksPath", "-e", "GIT_CONFIG_VALUE_0=/dev/null",
		"-e", "GIT_CONFIG_KEY_1=core.fsmonitor", "-e", "GIT_CONFIG_VALUE_1=false",
		"-v", b(volWorkspace)+":/workspace", "-v", n(volDesk)+":/desk", "-v", b(volKeys)+":/keys:ro", "-v", b(volShare)+":/share",
		"-v", b(volSkills)+":/skills",
	)
}

// taskPlaceholder is the task token the desk holds. The desk proxy puts the real one on the task's portal calls.
const taskPlaceholder = "moor-placeholder-task"

// taskArgs give the desk what its publish tool needs to call the portal as its task, through the desk proxy.
func taskArgs(s Spec) []string {
	if s.TaskToken == "" {
		return nil
	}
	return []string{"-e", "MOOR_PORTAL=" + s.Portal, "-e", "MOOR_TASK=" + string(s.Key.Task), "-e", "MOOR_TASK_TOKEN=" + taskPlaceholder}
}

func (d *Docker) probe(p Part) []string {
	switch kind(p) {
	case BoxProxy, DeskProxy:
		return []string{"nc", "-z", "127.0.0.1", "8080"}
	case Relay:
		return []string{"nc", "-z", "127.0.0.1", "8081"}
	case Box:
		return []string{"sh", "-c", "! command -v box-ready >/dev/null || exec box-ready; [ -f /run/user/" + d.uid() + "/redirect-ready ] && docker --host unix:///run/user/" + d.uid() + "/docker.sock version"}
	case Desk:
		return []string{"hc", "server", "status"}
	}
	return nil
}

// create makes the container of p and joins it to its networks, and starts nothing.
func (d *Docker) create(ctx context.Context, l layout, p Part) error {
	pl := d.plan(l, p)
	name := d.name(l.spec.Key.Task, string(p))
	args := append([]string{"create", "--name", name}, d.labels(l.spec.Key, string(p))...)
	if isBox(p) {
		args = append(args, "--label", labelBox+"="+string(l.spec.box()))
	}
	if l.spec.In != "" {
		args = append(args, "--label", labelIn+"="+string(l.spec.In))
	}
	args = append(append(args, pl.args...), imageOf(l.spec.Images, p))
	if _, err := d.run(ctx, args...); err != nil {
		return err
	}
	for _, j := range pl.join {
		a := []string{"network", "connect"}
		if j.ip != "" {
			a = append(a, "--ip", j.ip)
		}
		if _, err := d.run(ctx, append(a, j.net, name)...); err != nil {
			return err
		}
	}
	return nil
}

// DefaultBoxUID is the uid the Box's processes run as on the host: root in the agent's user namespace, and no account on
// any usual host. It sits above the ranges systemd and LXD hand to containers and below 2^31, and the nested Docker's
// subordinate uids follow it, so nothing in the Box runs as a person on the host. make test-docker links in 1000 where Docker is rootless.
var DefaultBoxUID = "2000000000"

// giveToAgent gives the Box's /, /tmp, /etc/hosts, /etc/hostname, /etc/resolv.conf and /dev/kvm to the agent's uid, and adds
// a line for each of hosts it lacks, so a second run changes nothing. Docker makes these root's, some at each start, and root outside the agent's user namespace
// shows there as nobody, so a tool that checks who owns a path refuses it. /dev/kvm is the Box's own node, so its owner changes nothing on the host. BoxAddr is the Box's own loopback: the agent and its services reach each other there, and a nested
// container reaches it through host-gateway, which the Box's dockerd points at the Box.
func (d *Docker) giveToAgent(ctx context.Context, name string, hosts []domain.EtcHost) error {
	args := []string{"exec", "-u", "0", name, "sh", "-c", "chown " + d.uid() + ":" + d.uid() + ` / /tmp /etc/hosts /etc/hostname /etc/resolv.conf && { [ ! -c /dev/kvm ] || chown ` + d.uid() + `:` + d.uid() + ` /dev/kvm; } && for l; do grep -qxF -- "$l" /etc/hosts || echo "$l" >> /etc/hosts; done`, "sh"}
	for _, h := range hosts {
		addr := h.Addr
		if addr == domain.BoxAddr {
			addr = "127.0.0.1"
		}
		args = append(args, addr+" "+string(h.Name))
	}
	_, err := d.run(ctx, args...)
	return err
}

// ensureVolumes creates the named volumes of the task that do not exist yet.
func (d *Docker) ensureVolumes(ctx context.Context, k Key, want []string) error {
	for _, v := range want {
		if _, err := d.run(ctx, append(append([]string{"volume", "create"}, d.labels(k, v)...), d.name(k.Task, v))...); err != nil {
			return err
		}
	}
	return nil
}

// dropBoxVolumes removes the volumes of the Box n whose generation label names another Box than k's. The other Boxes'
// volumes stay, as they may be mounted.
func (d *Docker) dropBoxVolumes(ctx context.Context, k Key, n domain.BoxName) error {
	have, err := d.taskObjects(ctx, "volume", k.Task)
	if err != nil {
		return err
	}
	var old []string
	for _, v := range have {
		if slices.Contains(ownVolumes(n), v.Labels[labelPart]) && keyOf(v.Labels).Gen != k.Gen {
			old = append(old, v.Name)
		}
	}
	return d.remove(ctx, "volume", old)
}

// remove deletes the named objects of one kind, doing nothing for none.
func (d *Docker) remove(ctx context.Context, kind string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	cmd := []string{kind, "rm"}
	if kind == "container" {
		cmd = append(cmd, "-f")
	}
	_, err := d.run(ctx, append(cmd, names...)...)
	return err
}

// volumeInit is what the volume setup does to each volume, mounted at /<name>. The keys get the key the desk signs in to
// the Box with, which lands under its final name last, so a run cut short leaves no half key behind.
func (d *Docker) volumeInit() map[string]string {
	u := d.uid()
	return map[string]string{
		volKeys: `[ -f /keys/id ] || { rm -f /keys/new /keys/new.pub && ssh-keygen -q -t ed25519 -N "" -f /keys/new ` +
			`&& mv /keys/new.pub /keys/id.pub && mv /keys/new /keys/id; } && chown -R ` + u + `:` + u + ` /keys`,
		volWorkspace: "chown " + u + ":" + u + " /workspace",
		volDesk:      "chown " + u + ":" + u + " /desk",
		volShare:     "chown " + u + ":" + u + " /share",
		volSkills:    "chown " + u + ":" + u + " /skills",
		volBoxCA:     "chown 65534:65534 /boxca",
		volDeskCA:    "chown 65534:65534 /deskca",
	}
}

// initVolumes sets up the volumes s makes, and no other: a launch in a held Box leaves that Box's volumes as they are.
func (d *Docker) initVolumes(ctx context.Context, s Spec) error {
	k := s.Key
	name := d.name(k.Task, "init")
	if err := d.removeNamed(ctx, name); err != nil {
		return err
	}
	args := append([]string{"run", "--rm", "--name", name}, d.labels(k, "init")...)
	args = append(args, "--network", "none", "--user", "root", "--entrypoint", "sh")
	var script []string
	inits := d.volumeInit()
	for _, v := range s.volumes() {
		args = append(args, "-v", d.name(k.Task, v)+":/"+v)
		script = append(script, inits[v])
	}
	_, err := d.run(ctx, append(args, s.Images.Box, "-c", strings.Join(script, " && "))...)
	return err
}

const readyTimeout = 5 * time.Minute

// readyNotes are the parts whose being ready Up tells, as the phase of the note.
var readyNotes = map[Part]string{Box: domain.PhaseBox, Desk: domain.PhaseDesk}

// waitReady gives the spec's Box to the agent, on every Up, as a runner restart may have cut the one that created it
// before it did, and waits for every part at the same time, the Box once it is given, and tells each part's note once it and the parts before it are ready, so
// the notes come in start order. The Box's memory guard is read when the Box is ready.
func (d *Docker) waitReady(ctx context.Context, l layout) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	var steps []step
	last := ""
	for _, p := range l.spec.parts() {
		ready, told := string(p)+" ready", string(p)+" told"
		var needs []string
		if isBox(p) {
			needs = []string{"given"}
			steps = append(steps, step{name: "given", run: func(ctx context.Context) error {
				return d.giveToAgent(ctx, d.name(l.spec.Key.Task, string(p)), l.spec.EtcHosts)
			}})
		}
		steps = append(steps, step{name: ready, needs: needs, run: func(ctx context.Context) error { return d.ready(ctx, l.spec, p) }},
			step{name: told, needs: slices.DeleteFunc([]string{ready, last}, func(n string) bool { return n == "" }), run: func(context.Context) error {
				if phase, ok := readyNotes[kind(p)]; ok {
					l.spec.note(phase, "")
				}
				return nil
			}})
		last = told
	}
	return runSteps(ctx, steps)
}

// ready waits for the part p to answer its probe, and for the Box tells whether its memory guard is on.
func (d *Docker) ready(ctx context.Context, s Spec, p Part) error {
	name := d.name(s.Key.Task, string(p))
	if err := d.waitPart(ctx, name, d.probe(p)); err != nil {
		return err
	}
	if kind(p) == Box {
		if g := d.guardBox(ctx, name); !g.On {
			s.note(domain.PhaseMemory, g.Note())
		}
	}
	return nil
}

// explainEnv is set on a wait's last probe alone, which tells the probe to say what holds it back: the explanation
// costs more than a probe that runs four times a second should.
const explainEnv = "BOX_READY_WHY=1"

func (d *Docker) waitPart(ctx context.Context, name string, cmd []string) error {
	for {
		_, err := d.run(ctx, append([]string{"exec", name}, cmd...)...)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return d.notReady(ctx, name, cmd, err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// notReady is the error of a wait that ended with its last probe failing as lastErr. A wait that ran out of time probes
// once more, asked to explain; one that was cancelled does not.
func (d *Docker) notReady(ctx context.Context, name string, cmd []string, lastErr error) error {
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		if _, err := d.run(lctx, append([]string{"exec", "-e", explainEnv, name}, cmd...)...); err != nil {
			lastErr = err
		}
	}
	logs, _ := d.run(lctx, "logs", "--tail", "20", name)
	return fmt.Errorf("docker: %s not ready: %w; last probe: %w; logs: %s", name, ctx.Err(), lastErr, logs)
}
