package docker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Key names one task's job on a host: the task, its run and its Box generation.
type Key struct {
	Task domain.TaskID
	Run  int64
	Gen  int64
}

// Newer reports whether k aims at a later Box generation than o, or at a later run of the same one.
func (k Key) Newer(o Key) bool {
	return k.Gen > o.Gen || (k.Gen == o.Gen && k.Run > o.Run)
}

type Images struct {
	Box, Desk, Relay, Proxy string
}

// Config is one adapter's view of the host. Every name it makes starts with Prefix, and it sees
// only objects whose product label is Prefix, so two prefixes never touch each other's tasks. Images are the
// images a task gets where its spec names none. Labels go on every container, network and volume it makes, beside
// its own.
type Config struct {
	Prefix string
	// DockerHost is the Docker daemon the adapter drives; empty is the runner's own environment.
	DockerHost string
	// UID is the uid the Box runs as; empty is DefaultBoxUID.
	UID string
	// NoKVM leaves /dev/kvm out of the Box.
	NoKVM bool
	// BoxReserve is the memory a Box leaves on a machine that is one task's own; zero is a shared machine, where it gets half.
	BoxReserve int64
	Images     Images
	Labels     map[string]string
	// SSHRelay is the static ssh-relay binary a resumable ssh copies into the Box; with none every ssh is plain.
	SSHRelay []byte
}

// Spec is everything Up needs for a task. Portal is the address the proxies read the task's policy at,
// and BoxToken and DeskToken are the tokens of the Box egress proxy and the desk proxy there. TaskToken is the
// task scope's token, which only the desk proxy holds: the desk holds a placeholder for its publish tool, and the
// desk proxy puts the token on its calls. A spec with none leaves both without one. BoxEnv are the variables the
// settings set in the Box, which hold no secret.
type Spec struct {
	Key       Key
	Portal    string
	BoxToken  string
	DeskToken string
	TaskToken string
	BoxEnv    []domain.EnvVar
	Images    Images
	// Warm, when set, gives the Box its image, no cache volume and inner Docker data from its golden volume.
	Warm *domain.WarmState
	// golden, set only by BuildWarm, takes the build Box's inner Docker data. That Box has no cache volume.
	golden string
	// boxOnly leaves out the desk and its proxy, as golden does, for the Box CheckWarm throws away.
	boxOnly bool
	// Save says SaveWarm will save the Box, so it gets no cache volume, which an image does not hold.
	Save bool
	// Note, when set, is told each step of Up as it happens: an image pulled, the containers started, the Box and then
	// the desk ready. The phases are domain's.
	Note func(phase, detail string)
	// NoBox brings up every part but the Box, which a task gets once its agent first needs a shell. An Up without it
	// later adds the Box and leaves the running parts alone.
	NoBox bool
	// BoxName is the Box Up brings up, MainBox when empty. Each Box of a task has its own container and inner Docker,
	// and every Box shares the task's work tree.
	BoxName domain.BoxName
	// Fresh starts the Box from the toolbox image with its own cache, leaving out Warm.
	Fresh bool
	// EtcHosts are the names written to the Box's /etc/hosts each time it starts.
	EtcHosts []domain.EtcHost
	// Revive starts each exited part again as it was, in start order, and waits for every part: see Docker.Up.
	Revive bool
	// Held is a Box a person holds, which leaves out the desk and its proxy as boxOnly does, and keeps its cache volume.
	Held bool
	// In is the key's task of a held Box this launch works in: the launch is the desk and its proxy alone, the desk on that
	// Box's inner network with its work tree, keys, share and skills. A start without In of a launch made with it joins it.
	In domain.TaskID
}

// boxSide is the task whose Box, inner network and shared volumes the desk of s uses.
func (s Spec) boxSide() domain.TaskID {
	if s.In != "" {
		return s.In
	}
	return s.Key.Task
}

func (s Spec) box() domain.BoxName {
	if s.BoxName == "" {
		return domain.MainBox
	}
	return s.BoxName
}

// boxPart is the part of the Box named n.
func boxPart(n domain.BoxName) Part { return Part(n.Part()) }

func isBox(p Part) bool {
	_, ok := domain.BoxOfPart(string(p))
	return ok
}

// kind is Box for the part of any Box, and p for the others.
func kind(p Part) Part {
	if isBox(p) {
		return Box
	}
	return p
}

func (s Spec) note(phase, detail string) {
	if s.Note != nil {
		s.Note(phase, detail)
	}
}

func (im Images) or(fallback Images) Images {
	pick := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	return Images{Box: pick(im.Box, fallback.Box), Desk: pick(im.Desk, fallback.Desk), Relay: pick(im.Relay, fallback.Relay), Proxy: pick(im.Proxy, fallback.Proxy)}
}

// ListGitCache is listGitCache with the host's Box image flag or else the Box image the portal offered. With neither it
// lists no mirrors, since no image can read them yet.
func (d *Docker) ListGitCache(ctx context.Context) ([]GitMirror, error) {
	image := d.boxImage()
	if image == "" {
		slog.Info("the git mirrors are not listed yet: the host has no Box image flag and the portal has named none", "prefix", d.cfg.Prefix)
		return nil, nil
	}
	return d.listGitCache(ctx, image)
}

// noteOffered remembers the images the portal names, each one it leaves empty keeping the one it named before.
func (d *Docker) noteOffered(im Images) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.offered = im.or(d.offered)
}

// boxImage is the Box image the host's flag names, or else the one the portal last offered, or empty before both.
func (d *Docker) boxImage() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.Images.or(d.offered).Box
}

func (im Images) missing() string {
	for _, p := range []struct{ name, image string }{{"box", im.Box}, {"desk", im.Desk}, {"relay", im.Relay}, {"proxy", im.Proxy}} {
		if p.image == "" {
			return p.name
		}
	}
	return ""
}

type Part string

const (
	BoxProxy  Part = "boxproxy"
	Relay     Part = "relay"
	Box       Part = "box"
	DeskProxy Part = "deskproxy"
	Desk      Part = "desk"
)

// parts is the start order, see startAfter. deskParts are those a task
// starts with, before it has a Box, and inParts those of a launch in a held Box, whose Box side is that Box's.
var (
	parts     = []Part{BoxProxy, Relay, Box, DeskProxy, Desk}
	deskParts = []Part{BoxProxy, Relay, DeskProxy, Desk}
	inParts   = []Part{DeskProxy, Desk}
)

func (s Spec) alone() bool { return s.boxOnly || s.golden != "" || s.Held }

func (s Spec) parts() []Part {
	switch {
	case s.alone():
		return parts[:3]
	case s.In != "":
		return inParts
	case s.NoBox:
		return deskParts
	}
	ps := slices.Clone(parts)
	ps[slices.Index(ps, Box)] = boxPart(s.box())
	return ps
}

type Container struct {
	Part Part
	Name string
	// Addr is the fixed address the container was created with, empty for one Docker picked.
	Addr string
	Key  Key
	// In is the held Box's task the launch of this part works in, empty for one that brings its own Box.
	In         domain.TaskID
	State      string
	Running    bool
	ExitCode   int
	FinishedAt time.Time
}

// Task is what List finds on the host for one task. Key is the newest key among its containers.
type Task struct {
	Key        Key
	Containers []Container
}

// Missing lists the parts of a task that have no container on the host. A Box is never missing: a task has none until
// its agent first needs a shell, and the next Box start makes one again.
func (t Task) Missing() []Part {
	var out []Part
	for _, p := range (Spec{NoBox: true, In: inOf(t.Containers)}).parts() {
		if !slices.ContainsFunc(t.Containers, func(c Container) bool { return c.Part == p }) {
			out = append(out, p)
		}
	}
	return out
}

// inOf is the held Box's task a part of the launch on the host was made in, empty when none was.
func inOf(cs []Container) domain.TaskID {
	for _, c := range cs {
		if c.In != "" {
			return c.In
		}
	}
	return ""
}

// joining is s in the held Box the launch on the host works in, for a start that names none, as a portal before a
// deploy may send.
func (s Spec) joining(have []Container) Spec {
	if s.In == "" {
		s.In = inOf(have)
	}
	return s
}

var (
	ErrStale = errors.New("docker: the key is older than the task's")
	ErrNotUp = errors.New("docker: the task is not up")
)

type Docker struct {
	cfg Config
	// warming keeps warm builds to one at a time, which the builder's objects rely on.
	warming sync.Mutex
	// mu guards flights, the pulls under way by image, so a start that needs an image another start or the background
	// pull is fetching waits on that pull.
	mu      sync.Mutex
	flights map[string]*flight
	// told are the images the portal has named since this runner started, which RemoveOldImages removes once named no
	// longer, local builds too. tidy keeps two of its runs from racing on the same images.
	told map[string]bool
	tidy sync.Mutex
	// offered are the images the portal last named to this runner, guarded by mu, which stand in for the images the
	// host was not given by flag.
	offered Images
	// driverMu guards driverKnown and systemd: whether Docker's cgroup driver is systemd, read once.
	driverMu    sync.Mutex
	driverKnown bool
	systemd     bool
}

var (
	prefixRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)
	taskRE   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

// uid is the uid the Box runs as.
func (d *Docker) uid() string {
	if d.cfg.UID != "" {
		return d.cfg.UID
	}
	return DefaultBoxUID
}

func New(cfg Config) (*Docker, error) {
	if !prefixRE.MatchString(cfg.Prefix) {
		return nil, fmt.Errorf("docker: prefix %q must be 1-24 of a-z 0-9 -", cfg.Prefix)
	}
	return &Docker{cfg: cfg, flights: map[string]*flight{}, told: map[string]bool{}}, nil
}

func checkSpec(s Spec) error {
	if err := checkTask(s.Key.Task); err != nil {
		return err
	}
	if s.Portal == "" || s.BoxToken == "" || (s.DeskToken == "" && !s.alone()) {
		return errors.New("docker: the proxies need the portal's address and their tokens")
	}
	if p := s.Images.missing(); p != "" {
		return fmt.Errorf("docker: no %s image: the portal named none for this task and the runner has no -%s-image flag", p, p)
	}
	return nil
}

func checkTask(t domain.TaskID) error {
	if !taskRE.MatchString(string(t)) {
		return fmt.Errorf("docker: task id %q cannot name a container", t)
	}
	return nil
}

const (
	labelProduct = "moor.product"
	labelTask    = "moor.task"
	labelRun     = "moor.run"
	labelGen     = "moor.gen"
	labelPart    = "moor.part"
	labelBox     = "moor.box"
	labelPass    = "moor.proxy-pass"
	labelIn      = "moor.in"
)

func (d *Docker) name(t domain.TaskID, what string) string {
	return d.cfg.Prefix + "-" + string(t) + "-" + what
}

func (d *Docker) labels(k Key, part string) []string {
	return append([]string{
		"--label", labelProduct + "=" + d.cfg.Prefix,
		"--label", labelTask + "=" + string(k.Task),
		"--label", labelRun + "=" + strconv.FormatInt(k.Run, 10),
		"--label", labelGen + "=" + strconv.FormatInt(k.Gen, 10),
		"--label", labelPart + "=" + part,
	}, d.extraLabels()...)
}

func (d *Docker) extraLabels() []string {
	var args []string
	for _, k := range slices.Sorted(maps.Keys(d.cfg.Labels)) {
		args = append(args, "--label", k+"="+d.cfg.Labels[k])
	}
	return args
}

func (d *Docker) taskFilter(t domain.TaskID) []string {
	return []string{"--filter", "label=" + labelProduct + "=" + d.cfg.Prefix, "--filter", "label=" + labelTask + "=" + string(t)}
}

func keyOf(labels map[string]string) Key {
	run, _ := strconv.ParseInt(labels[labelRun], 10, 64)
	gen, _ := strconv.ParseInt(labels[labelGen], 10, 64)
	return Key{Task: domain.TaskID(labels[labelTask]), Run: run, Gen: gen}
}

// newest is the task's key as the host shows it, false when no container carries one.
func newest(cs []Container) (Key, bool) {
	var k Key
	for i, c := range cs {
		if i == 0 || c.Key.Newer(k) {
			k = c.Key
		}
	}
	return k, len(cs) > 0
}
