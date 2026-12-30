// Package dockertest ties every Docker object a test makes to the test process, so a run that is killed before its
// cleanups leaves nothing for long: the next run's Sweep removes the objects of every owner that has ended. Sweep
// never touches an object without the label key it is given, so live Boxes and other people's objects are safe from it.
package dockertest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// OwnerLabel names the process that made an object: host, boot, PID namespace, PID and start time, slash-separated.
// A PID alone could belong to a later process; the start time tells them apart.
const OwnerLabel = "moor.test.owner"

// runnerLabelsEnv carries labels to the runners a test starts; cmd/runner puts them on every object it makes.
const runnerLabelsEnv = "MOOR_DOCKER_LABELS"

var self = sync.OnceValues(func() (string, error) { return ownerOf(strconv.Itoa(os.Getpid())) })

func ownerOf(pid string) (string, error) {
	host, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("dockertest: %w", err)
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", fmt.Errorf("dockertest: %w", err)
	}
	ns, err := os.Readlink("/proc/" + pid + "/ns/pid")
	if err != nil {
		return "", fmt.Errorf("dockertest: %w", err)
	}
	start, err := startOf(pid)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{host, strings.TrimSpace(string(boot)), ns, pid, start}, "/"), nil
}

// startOf is the start time of process pid in clock ticks since boot, field 22 of its stat. The fields are read
// after the command name, which may hold spaces.
func startOf(pid string) (string, error) {
	b, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return "", fmt.Errorf("dockertest: %w", err)
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(f) < 20 {
		return "", fmt.Errorf("dockertest: /proc/%s/stat has %d fields after the name", pid, len(f))
	}
	return f[19], nil
}

func owner() string {
	o, err := self()
	if err != nil {
		panic(fmt.Sprintf("dockertest: name this process: %v", err))
	}
	return o
}

// Labels mark an object as this process's, for an adapter's Config.
func Labels() map[string]string { return map[string]string{OwnerLabel: owner()} }

// Owned adds this process's label to docker arguments that make a container, network or volume, and gives any other
// arguments back as they are.
func Owned(args []string) []string {
	n := 0
	switch {
	case len(args) > 0 && (args[0] == "run" || args[0] == "create"):
		n = 1
	case len(args) > 1 && (args[0] == "network" || args[0] == "volume") && args[1] == "create":
		n = 2
	default:
		return args
	}
	return append(append(append([]string{}, args[:n]...), "--label", OwnerLabel+"="+owner()), args[n:]...)
}

// Main runs a package's tests. When they run against Docker it first sweeps what ended runs left, and hands its label
// to every runner the tests start. Each of after runs once the tests are over.
func Main(m *testing.M, after ...func()) {
	if os.Getenv("MOOR_TEST_DOCKER") == "1" {
		if err := prepare(); err != nil {
			fmt.Fprintf(os.Stderr, "dockertest: %v\n", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	for _, f := range after {
		f()
	}
	os.Exit(code)
}

func prepare() error {
	o, err := self()
	if err != nil {
		return fmt.Errorf("name this process: %w", err)
	}
	if err := os.Setenv(runnerLabelsEnv, OwnerLabel+"="+o); err != nil {
		return fmt.Errorf("dockertest: %w", err)
	}
	return Sweep(context.Background(), OwnerLabel)
}

// kind is one sort of object Sweep removes: how to list it, the format of its id, and how to remove it.
type kind struct {
	ls     []string
	id     string
	remove []string
}

// kinds are the objects Sweep removes, in the order it removes them: a network or volume in use cannot go.
var kinds = []kind{
	{[]string{"ps", "-a"}, "{{.ID}}", []string{"rm", "-f", "-v"}},
	{[]string{"network", "ls"}, "{{.ID}}", []string{"network", "rm", "-f"}},
	{[]string{"volume", "ls"}, "{{.Name}}", []string{"volume", "rm", "-f"}},
}

// Sweep removes every container, network and volume whose owner, the value of its label key, has ended. Test runs
// sweep OwnerLabel; a test of Sweep gives its objects a key of their own, so no other sweep sees them. It runs beside other runs' tests and
// sweeps. The sweeps of one host take turns: two at once would remove the same container, and Docker fails the second
// while the first is still removing it. Only a sweep of this host removes an object this host's run owned.
func Sweep(ctx context.Context, key string) error {
	me, err := self()
	if err != nil {
		return fmt.Errorf("name this process: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "moor-dockertest-sweep.lock"), os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return fmt.Errorf("dockertest: %w", err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("dockertest: lock %s: %w", lock.Name(), err)
	}
	gone, err := endedOwners(ctx, key, me)
	if err != nil {
		return err
	}
	for _, k := range kinds {
		if err := k.removeEnded(ctx, key, gone); err != nil {
			return err
		}
	}
	return nil
}

// removeEnded removes the objects of kind k whose owner under key gone says has ended.
func (k kind) removeEnded(ctx context.Context, key string, gone map[string]bool) error {
	objs, err := k.list(ctx, key)
	if err != nil {
		return err
	}
	var dead []string
	for _, o := range objs {
		if gone[o.owner] {
			dead = append(dead, o.id)
		}
	}
	if len(dead) == 0 {
		return nil
	}
	if out, err := exec.CommandContext(ctx, "docker", append(k.remove, dead...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("docker %s: %w: %s", strings.Join(k.remove, " "), err, out)
	}
	return nil
}

// endedOwners says, for every owner of a labelled object, whether it has ended. Sweep settles this once, before
// listing what to remove: an owner that ended while the sweep listed one kind after another would otherwise keep its
// containers and lose the networks and volumes they hold. An owner that has ended makes nothing more, so the listing
// after this holds every object it left.
func endedOwners(ctx context.Context, key, me string) (map[string]bool, error) {
	gone := map[string]bool{}
	for _, k := range kinds {
		objs, err := k.list(ctx, key)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if _, seen := gone[o.owner]; !seen {
				gone[o.owner] = ended(me, o.owner)
			}
		}
	}
	return gone, nil
}

type object struct{ id, owner string }

// list gives the objects of kind k that carry label key, each with its owner, the key's value.
func (k kind) list(ctx context.Context, key string) ([]object, error) {
	ls := append(slices.Clone(k.ls), "--filter", "label="+key, "--format", k.id+"\t{{.Label \""+key+"\"}}")
	out, err := exec.CommandContext(ctx, "docker", ls...).Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w", strings.Join(ls, " "), err)
	}
	var objs []object
	for line := range strings.Lines(string(out)) {
		if id, who, _ := strings.Cut(strings.TrimSpace(line), "\t"); id != "" {
			objs = append(objs, object{id, who})
		}
	}
	return objs, nil
}

// ended says whether the process an owner label names has ended, as seen by the process me names. A label of
// another host, of another PID namespace, or one it cannot read, could name a live process, so it has not ended.
func ended(me, who string) bool {
	m, w := strings.Split(me, "/"), strings.Split(who, "/")
	if len(w) != 5 || w[0] != m[0] {
		return false
	}
	if w[1] != m[1] {
		return true
	}
	if w[2] != m[2] {
		return false
	}
	start, err := startOf(w[3])
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && start != w[4]
}
