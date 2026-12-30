package domain_test

import (
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func fitHostFacts() domain.HostFacts {
	swap := uint64(4 << 30)
	return domain.HostFacts{KVM: true, KVMOpen: true, Tun: true, TunOpen: true, SwapFree: &swap, SwapFloor: 1 << 30,
		Processors: 4, CPUFloor: 2, UserManager: true, Linger: true}
}

// Each need's name is what the host lacks when it fails, so every sentence built from the name reads as a lack.
func TestEachNeedTheHostFailsReadsAsALackInEverySentenceBuiltFromItsName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		need string
		fail func(*domain.HostFacts)
		want string
	}{
		{"Docker", func(f *domain.HostFacts) { f.Docker = "permission denied" }, "It cannot run a task: it lacks Docker."},
		{"/dev/kvm", func(f *domain.HostFacts) { f.KVM = false }, "It cannot run a task: it lacks /dev/kvm."},
		{"/dev/net/tun", func(f *domain.HostFacts) { f.Tun = false }, "It cannot run a task: it lacks /dev/net/tun."},
		{"free swap", func(f *domain.HostFacts) { f.SwapFree = new(uint64) }, "It can run tasks, short of free swap."},
		{"processors", func(f *domain.HostFacts) { f.Processors = 1 }, "It can run tasks, short of processors."},
		{"user service manager", func(f *domain.HostFacts) { f.UserManager = false }, "It can run tasks, short of user service manager."},
		{"linger", func(f *domain.HostFacts) { f.Linger = false }, "It can run tasks, short of linger."},
		{"sole use of Docker", func(f *domain.HostFacts) { f.Runners = []string{"moor-runner-m-old.service"} }, "It cannot run a task: it lacks sole use of Docker."},
	}
	named := map[string]bool{}
	for _, c := range cases {
		named[c.need] = true
		f := fitHostFacts()
		c.fail(&f)
		lacking := append(f.Stopping(), f.Short()...)
		if len(lacking) != 1 || lacking[0] != c.need {
			t.Errorf("%s: the host lacks %q, want %q alone", c.need, lacking, c.need)
		}
		if got := f.Summary(); got != c.want {
			t.Errorf("%s: summary %q, want %q", c.need, got, c.want)
		}
		if stop := f.Stopping(); len(stop) > 0 {
			if got := "this host cannot run a task without " + strings.Join(stop, ", "); got != "this host cannot run a task without "+c.need {
				t.Errorf("%s: %q", c.need, got)
			}
		}
	}
	for _, l := range fitHostFacts().Lines() {
		if !named[l.Need] {
			t.Errorf("need %q has no row here: add how it fails and the sentence it then gives", l.Need)
		}
	}
}
