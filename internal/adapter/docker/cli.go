package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// BoxSlice is the systemd slice every container the runner starts is placed under, so one CPUQuota on it caps them all
// together. The runner has no root to set that quota; the host's owner does, once.
const BoxSlice = "moor-boxes.slice"

// sliceArgs is the flag that places a container in BoxSlice, empty unless Docker's cgroup driver is systemd, the only
// driver that reads a slice name. A failed read is not kept, so the next container asks again.
func (d *Docker) sliceArgs(ctx context.Context) []string {
	d.driverMu.Lock()
	defer d.driverMu.Unlock()
	if !d.driverKnown {
		out, err := d.run(ctx, "info", "--format", "{{.CgroupDriver}}")
		if err != nil {
			return nil
		}
		d.driverKnown, d.systemd = true, strings.TrimSpace(out) == "systemd"
	}
	if !d.systemd {
		return nil
	}
	return []string{"--cgroup-parent", BoxSlice}
}

// command is a docker CLI command aimed at the configured daemon. Every container it runs or creates goes under BoxSlice.
func (d *Docker) command(ctx context.Context, args ...string) *exec.Cmd {
	if len(args) > 0 && (args[0] == "run" || args[0] == "create") {
		args = append(append([]string{args[0]}, d.sliceArgs(ctx)...), args[1:]...)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	if d.cfg.DockerHost != "" {
		cmd.Env = append(os.Environ(), "DOCKER_HOST="+d.cfg.DockerHost)
	}
	return cmd
}

func (d *Docker) run(ctx context.Context, args ...string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := d.command(ctx, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), &cliError{args: strings.Join(args[:min(2, len(args))], " "), err: err, stderr: strings.TrimSpace(errOut.String())}
	}
	return out.String(), nil
}

// cliError is a docker command that failed, with what it wrote to stderr.
type cliError struct {
	args   string
	err    error
	stderr string
}

func (e *cliError) Error() string { return fmt.Sprintf("docker %s: %v: %s", e.args, e.err, e.stderr) }
func (e *cliError) Unwrap() error { return e.err }

// Is matches domain.ErrDockerDown when the CLI reached no daemon: a socket refused or gone, or a connection cut.
func (e *cliError) Is(target error) bool {
	return target == domain.ErrDockerDown && slices.ContainsFunc(notAnswering, func(s string) bool { return strings.Contains(e.stderr, s) })
}

var notAnswering = []string{"Cannot connect to the Docker daemon at ", "failed to connect to the docker API at ", "error during connect: "}

// vanished says an inspect failed only because containers it was named were removed after they were listed.
func vanished(err error) bool {
	var ce *cliError
	if !errors.As(err, &ce) || ce.stderr == "" {
		return false
	}
	for l := range strings.SplitSeq(ce.stderr, "\n") {
		if !strings.Contains(l, "No such container: ") {
			return false
		}
	}
	return true
}

// removing says a container removal failed only because the containers were already being removed or gone.
func removing(err error) bool {
	var ce *cliError
	if !errors.As(err, &ce) || ce.stderr == "" {
		return false
	}
	for l := range strings.SplitSeq(ce.stderr, "\n") {
		if !strings.Contains(l, "is already in progress") && !strings.Contains(l, "No such container: ") {
			return false
		}
	}
	return true
}

// removeNamed removes the named container so one of that name can be made next. A removal of it already in progress, as
// a cut start's cleanup leaves, is waited out rather than failed on.
func (d *Docker) removeNamed(ctx context.Context, name string) error {
	_, err := d.run(ctx, "rm", "-f", name)
	if err == nil || !removing(err) {
		return err
	}
	return awaitNone(ctx, name, func(ctx context.Context) (bool, error) {
		_, err := d.run(ctx, "container", "inspect", "--format", "{{.Id}}", name)
		if vanished(err) {
			return true, nil
		}
		return false, err
	})
}

// awaitNone polls gone until it says the containers named by what are gone, for at most goneWait.
func awaitNone(ctx context.Context, what string, gone func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, goneWait)
	defer cancel()
	for {
		ok, err := gone(ctx)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for %s to be removed: %w", what, context.Cause(ctx))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// listWait bounds a docker list or inspect, which answers in about a second: one that hangs is killed, not waited on.
const listWait = 30 * time.Second

func (d *Docker) lines(ctx context.Context, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	out, err := d.run(ctx, args...)
	return strings.Fields(out), err
}

type inspected struct {
	ID   string `json:"Id"`
	Name string
	// Size is an image's bytes; a container's is not read. Created is when an image or a container was made, and
	// CreatedAt when a volume was, both as Docker writes them.
	Size      int64
	Created   string
	CreatedAt string
	Labels    map[string]string
	Mounts    []struct{ Name, Destination string }
	Config    struct {
		Image  string
		Labels map[string]string
		Env    []string
	}
	HostConfig struct {
		Memory, MemorySwap int64
	}
	State struct {
		Status     string
		Running    bool
		ExitCode   int
		FinishedAt time.Time
	}
	IPAM struct {
		Config []struct{ Subnet string }
	}
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress  string
			IPAMConfig *struct{ IPv4Address string }
		}
	}
}

// mounted is the volume mounted at dest, empty for none.
func (c inspected) mounted(dest string) string {
	for _, m := range c.Mounts {
		if m.Destination == dest {
			return m.Name
		}
	}
	return ""
}

func (d *Docker) inspect(ctx context.Context, kind string, names []string) ([]inspected, error) {
	if len(names) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	out, err := d.run(ctx, append([]string{kind, "inspect"}, names...)...)
	// A container removed between its listing and this inspect is left out; the others are still on stdout.
	if err != nil && (kind != "container" || !vanished(err)) {
		return nil, err
	}
	var got []inspected
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		return nil, fmt.Errorf("docker %s inspect: %w", kind, err)
	}
	return got, nil
}

func (d *Docker) containers(ctx context.Context, filters ...string) ([]Container, error) {
	ids, err := d.lines(ctx, append([]string{"ps", "-a", "-q", "--filter", "label=" + labelProduct + "=" + d.cfg.Prefix}, filters...)...)
	if err != nil {
		return nil, err
	}
	got, err := d.inspect(ctx, "container", ids)
	if err != nil {
		return nil, err
	}
	cs := make([]Container, 0, len(got))
	for _, c := range got {
		cs = append(cs, Container{
			Part: Part(c.Config.Labels[labelPart]), Name: strings.TrimPrefix(c.Name, "/"), Addr: fixedAddr(c),
			Key: keyOf(c.Config.Labels), In: domain.TaskID(c.Config.Labels[labelIn]), State: c.State.Status, Running: c.State.Running, ExitCode: c.State.ExitCode,
			FinishedAt: c.State.FinishedAt,
		})
	}
	return cs, nil
}

func fixedAddr(c inspected) string {
	for _, n := range c.NetworkSettings.Networks {
		if n.IPAMConfig != nil && n.IPAMConfig.IPv4Address != "" {
			return n.IPAMConfig.IPv4Address
		}
	}
	return ""
}

func (d *Docker) taskContainers(ctx context.Context, t domain.TaskID) ([]Container, error) {
	return d.containers(ctx, "--filter", "label="+labelTask+"="+string(t))
}

func (d *Docker) taskObjects(ctx context.Context, kind string, t domain.TaskID) ([]inspected, error) {
	names, err := d.lines(ctx, append([]string{kind, "ls", "-q"}, d.taskFilter(t)...)...)
	if err != nil {
		return nil, err
	}
	return d.inspect(ctx, kind, names)
}
