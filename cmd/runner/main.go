// Command runner runs tasks on a host and dials out to the portal.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/adapter/kube"
	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
)

var version = "dev"

// content is the checksum of this runner built without its version, which make runner-dist stamps in.
var content string

func main() {
	if err := run(os.Args[1:]); err != nil {
		report(os.Stderr, os.Args[1:], err)
		os.Exit(1)
	}
}

// byHand are the commands a person runs and reads to its end, whose error is the last sentence they read.
var byHand = map[string]bool{"join": true, "check": true}

// report writes how the command in args failed: one plain line for a command run by hand, else a log record, as a
// service manager's journal keeps the long-running runner's.
func report(w io.Writer, args []string, err error) {
	if len(args) > 0 && byHand[args[0]] {
		_, _ = fmt.Fprintf(w, "moor-runner: %v\n", err)
		return
	}
	slog.Error("runner", "err", err)
}

// options are what a runner needs to serve a portal: where it dials, who it is, the key it proves it
// with, and the Docker objects it makes.
type options struct {
	portal, id, keyFile, prefix string
	images                      docker.Images
	slots                       int
	cloneURL                    string
	keepImages                  bool
	gitFreeFloor                int64
	// provider is where tasks run: providerDocker on this host's Docker, providerKube in one pod per task.
	provider, uid         string
	namespace, kubectl    string
	podShape, vmhostImage string
	guestMemory           string
	pod                   kube.PodSpec
	diskFlags             diskFlags
	disk                  diskLimits
}

const (
	providerDocker = "docker"
	providerKube   = "kube"
)

// flags adds the options' flags to fs. portalHelp says what -portal means to the command.
func (o *options) flags(fs *flag.FlagSet, portalHelp string) {
	fs.StringVar(&o.portal, "portal", "", portalHelp)
	fs.StringVar(&o.id, "id", "", "this runner's id, as the portal enrolled it")
	fs.StringVar(&o.keyFile, "key", "", "file holding this runner's ed25519 seed, base64")
	fs.StringVar(&o.prefix, "prefix", "moor", "prefix of every Docker object the runner makes")
	fs.StringVar(&o.images.Box, "box-image", "", "Box image of a task whose start names none; the portal names it")
	fs.StringVar(&o.images.Desk, "desk-image", "", "desk image of a task whose start names none")
	fs.StringVar(&o.images.Relay, "relay-image", "", "relay image of a task whose start names none")
	fs.StringVar(&o.images.Proxy, "proxy-image", "", "proxy image of a task whose start names none")
	fs.IntVar(&o.slots, "slots", 1, "Boxes this host runs at once to start with, or tasks with -provider kube; the member who added the host changes it on the Hosts page, which then outranks this")
	fs.StringVar(&o.cloneURL, "clone-url", runner.DefaultCloneURL, "clone URL of a task's repository, {host} and {path} filled in")
	fs.BoolVar(&o.keepImages, "keep-old-images", false, "leave the task images of other releases on the host instead of removing the ones no container uses")
	fs.Int64Var(&o.gitFreeFloor, "git-cache-free-floor", domain.DefaultGitCacheLimits().FreeFloor,
		"bytes of free disk under which a task start leaves its repository's git mirror as it is; 0 turns the check off")
	fs.StringVar(&o.provider, "provider", providerDocker, "where tasks run: docker on this host, or kube in one pod per task in -namespace")
	fs.StringVar(&o.uid, "uid", "", "uid the Box runs as; empty is the Docker adapter's default")
	fs.StringVar(&o.namespace, "namespace", "moor-boxes", "Kubernetes namespace of the task pods, for -provider kube")
	fs.StringVar(&o.kubectl, "kubectl", "kubectl", "kubectl binary, for -provider kube")
	fs.StringVar(&o.pod.Image, "boxhost-image", "", "image of a task's pod, which runs its dockerd, for -provider kube")
	fs.StringVar(&o.podShape, "pod-shape", kube.ShapeBoxhost, "shape of a task's pod, for -provider kube: boxhost runs dockerd in the pod, vm runs it in a cloud-hypervisor guest")
	fs.StringVar(&o.vmhostImage, "vmhost-image", "", "image of a task's pod that runs the guest VM, for -pod-shape vm")
	fs.StringVar(&o.pod.Memory, "pod-memory", "", "memory limit of a boxhost task's pod (default 16Gi), for -provider kube")
	fs.StringVar(&o.guestMemory, "guest-memory", "16Gi", "guest RAM of a vm task's pod, in Mi or Gi; the pod's limit is computed from it, for -pod-shape vm")
	fs.StringVar(&o.pod.CPU, "pod-cpu", "4", "CPU limit of a task's pod, for -provider kube; whole vCPUs under -pod-shape vm")
	fs.StringVar(&o.pod.Storage, "pod-storage", "20Gi", "size of a task pod's Docker volume claim, for -provider kube; the size it starts at under -pod-shape vm")
	fs.StringVar(&o.diskFlags.max, "pod-storage-max", "60Gi", "size a vm task's claim grows to at most; equal to -pod-storage turns growing off, for -pod-shape vm")
	fs.StringVar(&o.diskFlags.step, "disk-step", "20Gi", "how much a vm task's claim grows at once, for -pod-shape vm")
	fs.StringVar(&o.diskFlags.below, "disk-grow-below", "5Gi", "free space in the guest under which its claim grows, for -pod-shape vm")
}

func parse(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("runner", flag.ContinueOnError)
	o.flags(fs, "the portal's link URL, such as wss://portal.example.com/runner/link")
	if err := fs.Parse(args); err != nil {
		return o, fmt.Errorf("flags: %w", err)
	}
	if err := o.identify(); err != nil {
		return o, err
	}
	if err := checkSlots(o.slots); err != nil {
		return o, err
	}
	switch o.provider {
	case providerDocker:
	case providerKube:
		if err := o.checkPod(); err != nil {
			return o, err
		}
	default:
		return o, fmt.Errorf("-provider %q: want docker or kube", o.provider)
	}
	return o, nil
}

// identify checks -portal, -id and -key, and takes the id and key of the one host joined by approval when -portal
// comes alone.
func (o *options) identify() error {
	if o.portal != "" && o.id == "" && o.keyFile == "" {
		var err error
		o.id, o.keyFile, err = joinedHost()
		return err
	}
	if o.portal == "" || o.id == "" || o.keyFile == "" {
		return errors.New("-portal, -id and -key are required")
	}
	return nil
}

// checkPod checks the pod flags of -provider kube and sets the pod's image and shape from them.
func (o *options) checkPod() error {
	switch o.podShape {
	case kube.ShapeBoxhost:
		if o.pod.Image == "" {
			return errors.New("-provider kube needs -boxhost-image")
		}
		if o.pod.Memory == "" {
			o.pod.Memory = "16Gi"
		}
	case kube.ShapeVM:
		if err := o.checkVMPod(); err != nil {
			return err
		}
		var err error
		if o.disk, err = o.diskFlags.limits(o.pod.Storage); err != nil {
			return err
		}
	default:
		return fmt.Errorf("-pod-shape %q: want boxhost or vm", o.podShape)
	}
	o.pod.Shape = o.podShape
	return nil
}

// checkVMPod checks the flags of the vm shape and sets the pod's image and guest RAM from them.
func (o *options) checkVMPod() error {
	if o.vmhostImage == "" {
		return errors.New("-pod-shape vm needs -vmhost-image")
	}
	if o.pod.Memory != "" {
		return errors.New("-pod-memory: the vm shape sizes its pod from -guest-memory")
	}
	if n, err := strconv.Atoi(o.pod.CPU); err != nil || n < 1 {
		return fmt.Errorf("-pod-cpu %q: the vm shape wants a whole number of vCPUs", o.pod.CPU)
	}
	g, err := parseGuest(o.guestMemory)
	if err != nil {
		return err
	}
	o.pod.Guest, o.pod.Image = g, o.vmhostImage
	return nil
}

// parseGuest reads -guest-memory, a whole number of Mi or Gi, as bytes.
func parseGuest(s string) (int64, error) {
	for suffix, shift := range map[string]uint{"Gi": 30, "Mi": 20} {
		if v, ok := strings.CutSuffix(s, suffix); ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				return n << shift, nil
			}
		}
	}
	return 0, fmt.Errorf("-guest-memory %q: want a whole number of Mi or Gi, such as 16Gi", s)
}

// checkArgv parses a runner's argv without acting on it, so an update can refuse a build that would not start.
func checkArgv(args []string) error {
	var err error
	switch {
	case len(args) == 0:
	case args[0] == "join":
		_, err = parseJoin(args[1:])
	default:
		_, err = parse(args)
	}
	return err
}

func checkSlots(n int) error {
	if n < 1 {
		return fmt.Errorf("-slots %d: a host runs at least one Box at once", n)
	}
	return nil
}

func run(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) > 0 && args[0] == "join" {
		return join(ctx, args[1:], hostEnv())
	}
	if len(args) > 0 && args[0] == "check" {
		return check(ctx, args[1:], os.Stdout, thisHost())
	}
	if len(args) > 0 && args[0] == "version" {
		if err := checkArgv(args[1:]); err != nil {
			return err
		}
		return say(os.Stdout, "%s\n", version)
	}
	o, err := parse(args)
	if err != nil {
		return err
	}
	return serve(ctx, o)
}

// labelsEnv holds labels the runner puts on every Docker object it makes, key=value pairs split by commas. The Docker
// tests set it, so a later run can remove what a killed run's runner left.
const labelsEnv = "MOOR_DOCKER_LABELS"

func envLabels() (map[string]string, error) {
	labels := map[string]string{}
	s := os.Getenv(labelsEnv)
	if s == "" {
		return labels, nil
	}
	for kv := range strings.SplitSeq(s, ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%s: %q is not key=value", labelsEnv, kv)
		}
		labels[k] = v
	}
	return labels, nil
}

// serve links to the portal and runs its tasks until ctx ends. A runner the portal says is revoked has
// removed its tasks' containers by then, and ends without an error, so a service manager does not restart it.
func serve(ctx context.Context, o options) error {
	key, err := readKey(o.keyFile)
	if err != nil {
		return err
	}
	labels, err := envLabels()
	if err != nil {
		return err
	}
	h, s, err := o.host(labels)
	if err != nil {
		return err
	}
	up, err := hostUpdater(version)
	if err != nil {
		return err
	}
	if p, ok := h.(*podHost); ok && o.disk != (diskLimits{}) {
		go p.growDisks(ctx, o.disk)
	}
	agent := link.AgentConfig{URL: o.portal, Runner: domain.RunnerID(o.id), Key: key, Build: version, Content: content, Facts: helloFacts(o.probe(), o.id)}
	cfg := o.config(agent, h, s)
	err = runUpdating(ctx, cfg, up)
	switch {
	case errors.Is(err, runner.ErrRevoked):
		slog.Warn("this host was revoked in the portal; its task containers are removed and the runner ends")
		return nil
	case errors.Is(err, runner.ErrUpdated), errors.Is(err, errRolledBack):
		return fmt.Errorf("%w; ending with an error so the service manager starts the binary now in place", err)
	case err != nil:
		return fmt.Errorf("run: %w", err)
	}
	return nil
}

// probe is the host probe of the provider -provider names.
func (o options) probe() hostProbe {
	p := thisHost()
	if o.provider == providerKube {
		p.provider = domain.ProviderKube
	}
	return p
}

// host is the host -provider names and the sessions in its desks. Labels go on every Docker object it makes.
func (o options) host(labels map[string]string) (runner.Host, sessions, error) {
	argv := []string{"harness"}
	if o.provider == providerKube {
		open := func(addr string) (podDocker, error) {
			d, err := docker.New(o.podDocker(addr, labels))
			if err != nil {
				return nil, fmt.Errorf("docker: %w", err)
			}
			return host{d}, nil
		}
		p := newPodHost(kube.Kube{Namespace: o.namespace, Kubectl: o.kubectl}, o.prefix, o.pod, open)
		return p, sessions{connect: p.connect, attach: p.attach, clear: p.clear, argv: argv}, nil
	}
	d, err := docker.New(docker.Config{Prefix: o.prefix, UID: o.uid, Images: o.images, Labels: labels, SSHRelay: sshRelay()})
	if err != nil {
		return nil, sessions{}, fmt.Errorf("docker: %w", err)
	}
	var h runner.Host = host{d}
	if o.keepImages {
		h = keepingImages{host{d}}
	}
	return h, sessions{connect: host{d}.connect, attach: host{d}.attach, clear: host{d}.clear, argv: argv}, nil
}

// podDocker is the Docker adapter's config for the dockerd of a task pod at addr. Neither shape gives the Box
// /dev/kvm: a boxhost pod has none, and a VM guest has one only where the node allows nested virtualisation, so a Box
// that asked for it would not start on the rest. The guest holds its whole id range, so the VM shape runs the normal
// task images with the default uid.
func (o options) podDocker(addr string, labels map[string]string) docker.Config {
	c := docker.Config{Prefix: o.prefix, DockerHost: addr, UID: o.uid, NoKVM: true, Images: o.images, Labels: labels, SSHRelay: sshRelay()}
	if o.podShape == kube.ShapeVM {
		c.BoxReserve = kube.GuestReserve
	}
	return c
}

// gitCacheWait bounds how long a start waits behind another start's fill of its mirror before it fetches on its own.
const gitCacheWait = 10 * time.Minute

// newRunner is where the adapters meet the runner.
func newRunner(agent link.AgentConfig, h runner.Host, s runner.Sessions, cloneURL string) *runner.Runner {
	return runner.New(runnerConfig(agent, h, s, cloneURL))
}

// config is the runner's config with the options' clone URL and slots.
func (o options) config(agent link.AgentConfig, h runner.Host, s runner.Sessions) runner.Config {
	cfg := runnerConfig(agent, h, s, o.cloneURL)
	cfg.Slots = o.slots
	cfg.TasksElsewhere = o.provider == providerKube
	cfg.GitCache.Limits.FreeFloor = o.gitFreeFloor
	cfg.HeldDir = filepath.Join(filepath.Dir(o.keyFile), "held")
	return cfg
}

func runnerConfig(agent link.AgentConfig, h runner.Host, s runner.Sessions, cloneURL string) runner.Config {
	return runner.Config{
		Dial: dialer(agent), Host: h, Sessions: s, CloneURL: cloneURL,
		Build: agent.Build, Machine: string(agent.Runner), Slots: 1, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		GitCache: runner.GitCache{Limits: domain.DefaultGitCacheLimits(), Wait: gitCacheWait},
	}
}

func readKey(path string) (ed25519.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 1<<10))
	if err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("key: %s does not hold a base64 ed25519 seed", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
