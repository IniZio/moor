package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	rootDaemon     = "echo '29.1.0|[name=seccomp,profile=builtin]'"
	rootlessDaemon = "echo '29.1.0|[name=seccomp,profile=builtin name=rootless]'"
)

// deviceHost is a host whose Docker daemon says rootless or not, and whose devices are each there and open, there
// but shut to this user, or missing. A folder stands in for a device that nobody can open, as root cannot be shut out of a file.
func deviceHost(t *testing.T, daemon, kvm string) []string {
	t.Helper()
	devices := []string{"net/tun"}
	if kvm != "missing" {
		devices = append(devices, "kvm")
	}
	cmds := map[string]string{}
	for k, v := range everything {
		cmds[k] = v
	}
	cmds["docker"] = daemon
	p := checkHost(t, devices, cmds)
	if kvm == "shut" {
		path := filepath.Join(p.dev, "kvm")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lines, _ := checkLines(t, p)
	return lines
}

func TestCheckSaysYesToADeviceThatIsThereUnderARootDaemonThoughThisUserCannotOpenIt(t *testing.T) {
	lines := deviceHost(t, rootDaemon, "shut")
	if !strings.HasPrefix(lines[1], "yes  /dev/kvm") || strings.Contains(lines[1], "for this user") {
		t.Errorf("kvm line %q, want yes, with no claim about this user", lines[1])
	}
	t.Logf("moor-runner check, root daemon, /dev/kvm shut to this user:\n%s", strings.Join(lines, "\n"))
}

func TestCheckSaysNoToADeviceThisUserCannotOpenUnderARootlessDaemon(t *testing.T) {
	lines := deviceHost(t, rootlessDaemon, "shut")
	if !strings.HasPrefix(lines[1], "no   /dev/kvm") || !strings.Contains(lines[1], "add this user to the kvm group") || strings.Contains(lines[1], "nested virtualisation") {
		t.Errorf("kvm line %q, want no, naming the kvm group", lines[1])
	}
	t.Logf("moor-runner check, rootless daemon, /dev/kvm shut to this user:\n%s", strings.Join(lines, "\n"))
}

func TestCheckSaysYesToADeviceThisUserOpensUnderARootlessDaemon(t *testing.T) {
	lines := deviceHost(t, rootlessDaemon, "open")
	if !strings.HasPrefix(lines[1], "yes  /dev/kvm opens for this user") {
		t.Errorf("kvm line %q, want yes, opens for this user", lines[1])
	}
	t.Logf("moor-runner check, rootless daemon, /dev/kvm open:\n%s", strings.Join(lines, "\n"))
}

func TestCheckSaysNoToAMissingDeviceUnderEitherDaemon(t *testing.T) {
	for name, daemon := range map[string]string{"root": rootDaemon, "rootless": rootlessDaemon} {
		lines := deviceHost(t, daemon, "missing")
		if !strings.HasPrefix(lines[1], "no   /dev/kvm") || !strings.Contains(lines[1], "nested virtualisation") || strings.Contains(lines[1], "kvm group") {
			t.Errorf("%s daemon: kvm line %q, want no, naming KVM and not the group", name, lines[1])
		}
		t.Logf("moor-runner check, %s daemon, /dev/kvm missing:\n%s", name, strings.Join(lines, "\n"))
	}
}
