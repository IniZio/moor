package docker

import (
	"strings"
	"testing"
)

func TestTheGuardRowSaysWhatCommandsMayUseOrWhyTheGuardIsOff(t *testing.T) {
	for _, c := range []struct{ split, confirm, want string }{
		{"split", "on 16106127360 15837691904", "on: commands may use 14.8 GiB of the Box's 15.0 GiB, so one that runs out of memory stops alone and the Box keeps running"},
		{"v1", "", "off on this machine, as it runs cgroup v1, which cannot split a Box's memory. A command that runs out of memory may stop the whole Box"},
		{"nolimit", "", "off on this machine, as the Box has no memory limit."},
		{"small 805306368", "", "off on this machine, as the Box's limit of 768 MiB is under 1.0 GiB."},
		{"failed mount: permission denied", "", "off on this machine, as the Box's memory groups could not be made: mount: permission denied."},
		{"split", "old", "off on this machine, as the Box image is older than the memory guard."},
	} {
		if got := guardOf(c.split, c.confirm).Note(); !strings.HasPrefix(got, c.want) {
			t.Errorf("split %q, confirm %q: %q, want it to start %q", c.split, c.confirm, got, c.want)
		}
	}
}
