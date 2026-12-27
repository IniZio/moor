package docker

import (
	"strings"
	"testing"
)

func TestTheGuardRowSaysWhyTheGuardIsOff(t *testing.T) {
	for _, c := range []struct{ split, want string }{
		{"v1", "off on this machine, as it runs cgroup v1, which cannot split a Box's memory. A command that runs out of memory may stop the whole Box"},
		{"nolimit", "off on this machine, as the Box has no memory limit."},
		{"small 805306368", "off on this machine, as the Box's limit of 768 MiB is under 1.0 GiB."},
		{"old", "off on this machine, as the Box image is older than the memory guard."},
		{"failed mount: permission denied", "off on this machine, as the Box's memory groups could not be made: mount: permission denied."},
	} {
		if got := guardOf(c.split).Note(); !strings.HasPrefix(got, c.want) {
			t.Errorf("split %q: %q, want it to start %q", c.split, got, c.want)
		}
	}
}
