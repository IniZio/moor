package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/hostcheck"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/runner"
)

// hostProbe is where the check reads the host: its devices, its meminfo and its processor count. Commands come from PATH.
type hostProbe struct {
	dev, meminfo string
	processors   int
	// provider is where tasks run, as -provider says; empty reads as a Docker host.
	provider string
}

func thisHost() hostProbe {
	return hostProbe{dev: "/dev", meminfo: "/proc/meminfo", processors: runtime.NumCPU()}
}

// readKube is the facts of a Kubernetes host, which say what its task pods can do, not what the runner's own pod has.
// A task pod runs without /dev/kvm, its sleep deletes the pod and its processes, and no warm state is saved. Its
// dockerd is the pod's own, so the runner's Docker says nothing here.
func (p hostProbe) readKube() hostcheck.Facts {
	tun := filepath.Join(p.dev, "net", "tun")
	f := hostcheck.Facts{
		Provider: domain.ProviderKube, Tun: exists(tun), TunOpen: opens(tun),
		SwapFloor: machine.DefaultSwapFloor, Processors: p.processors, CPUFloor: machine.DefaultCPUFloor,
	}
	if b, err := os.ReadFile(p.meminfo); err == nil {
		f.SwapFree = runner.SwapFree(string(b))
	}
	return f
}

// read is the host's facts against the floors the portal places tasks by.
func (p hostProbe) read(ctx context.Context) hostcheck.Facts {
	if p.provider == domain.ProviderKube {
		return p.readKube()
	}
	kvm, tun := filepath.Join(p.dev, "kvm"), filepath.Join(p.dev, "net", "tun")
	f := hostcheck.Facts{
		KVM: exists(kvm), KVMOpen: opens(kvm), Tun: exists(tun), TunOpen: opens(tun),
		SleepKeeps: true, Warm: true,
		SwapFloor: machine.DefaultSwapFloor, Processors: p.processors, CPUFloor: machine.DefaultCPUFloor,
	}
	systemd := false
	if info, err := command(ctx, "docker", "info", "--format", "{{.ServerVersion}}|{{.SecurityOptions}}|{{.CgroupDriver}}"); err != nil {
		f.Docker = err.Error()
	} else {
		f.Rootless = strings.Contains(info, "rootless")
		systemd = strings.HasSuffix(info, "|systemd")
	}
	if systemd {
		f.SliceCap = max(p.processors-4, 1)
		quota, err := command(ctx, "systemctl", "show", docker.BoxSlice, "-p", "CPUQuotaPerSecUSec", "--value")
		f.SliceCapped = err == nil && quota != "" && quota != "infinity"
	}
	if b, err := os.ReadFile(p.meminfo); err == nil {
		f.SwapFree = runner.SwapFree(string(b))
	}
	_, err := command(ctx, "systemctl", "--user", "show-environment")
	f.UserManager = err == nil
	if f.UserManager {
		f.Runners = runningRunners(ctx)
	}
	if u, err := user.Current(); err == nil {
		out, err := command(ctx, "loginctl", "show-user", u.Username, "--property=Linger", "--value")
		f.Linger = err == nil && out == "yes"
	}
	return f
}

// runningRunners is the moor runner services that run for this user. One that a revoke ended stays installed but
// shares nothing, so only a running one counts.
func runningRunners(ctx context.Context) []string {
	out, err := command(ctx, "systemctl", "--user", "list-units", "--plain", "--no-legend", "--state=active,activating", domain.RunnerUnitPrefix+"*.service")
	if err != nil {
		return nil
	}
	var units []string
	for _, line := range strings.Split(out, "\n") {
		if name, _, _ := strings.Cut(strings.TrimSpace(line), " "); strings.HasPrefix(name, domain.RunnerUnitPrefix) {
			units = append(units, name)
		}
	}
	return units
}

// exists tells whether the host has the device. The runner passes it to Docker by path and never opens it, so a daemon
// running as root hands it to a Box whether or not this user could.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// opens tells whether this user may open the device for reading and writing, which a rootless daemon, running as this user, needs.
func opens(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func command(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if first, _, _ := strings.Cut(text, "\n"); first != "" {
			return "", errors.New(first)
		}
		return "", err //nolint:wrapcheck // the check shows the command's own words
	}
	return text, nil
}

// factsWithin bounds the read, so a Docker that never answers shows as one that does not, and the link still comes up.
const factsWithin = 10 * time.Second

// helloFacts is what each hello of the runner id tells the portal of the host p reads.
func helloFacts(p hostProbe, id string) func(context.Context) *hostcheck.Facts {
	return func(ctx context.Context) *hostcheck.Facts {
		ctx, cancel := context.WithTimeout(ctx, factsWithin)
		defer cancel()
		f := p.read(ctx)
		f.Runners = otherRunners(f.Runners, id)
		return &f
	}
}

// otherRunners is units without the service of the runner id, which is no other runner.
func otherRunners(units []string, id string) []string {
	return slices.DeleteFunc(units, func(u string) bool { return id != "" && u == unitName(id) })
}

// check prints the host's facts, one line per need, and fails when a lack stops every task. -json prints the facts
// and leaves the verdict to the reader.
func check(ctx context.Context, args []string, out io.Writer, p hostProbe) error {
	fs := flag.NewFlagSet("runner check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the facts as JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("flags: %w", err)
	}
	f := p.read(ctx)
	if *asJSON {
		if err := json.NewEncoder(out).Encode(f); err != nil {
			return fmt.Errorf("output: %w", err)
		}
		return nil
	}
	return printChecked(out, f)
}

func printChecked(out io.Writer, f hostcheck.Facts) error {
	if err := f.Print(out); err != nil {
		return fmt.Errorf("print the check: %w", err)
	}
	if stop := f.Stopping(); len(stop) > 0 {
		return fmt.Errorf("this host cannot run a task without %s", strings.Join(stop, ", "))
	}
	return nil
}
