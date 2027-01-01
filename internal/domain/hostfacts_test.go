package domain_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func fitHostFacts() domain.HostFacts {
	swap := uint64(4 << 30)
	return domain.HostFacts{
		KVM: true, KVMOpen: true, Tun: true, TunOpen: true, SwapFree: &swap, SwapFloor: 1 << 30,
		Processors: 4, CPUFloor: 2, UserManager: true, Linger: true,
	}
}

// lacksAlone fails unless f lacks need alone and says so in want, the sentence moor host add ends with.
func lacksAlone(t *testing.T, f domain.HostFacts, need, want string) {
	t.Helper()
	if lacking := append(f.Stopping(), f.Short()...); len(lacking) != 1 || lacking[0] != need {
		t.Errorf("%s: the host lacks %q, want %q alone", need, lacking, need)
	}
	if got := f.Summary(); got != want {
		t.Errorf("%s: summary %q, want %q", need, got, want)
	}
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
		lacksAlone(t, f, c.need, c.want)
	}
	for _, l := range fitHostFacts().Lines() {
		if !named[l.Need] {
			t.Errorf("need %q has no row here: add how it fails and the sentence it then gives", l.Need)
		}
	}
}

func TestAKubeHostWithoutKVMStillRunsTasks(t *testing.T) {
	t.Parallel()
	f := fitHostFacts()
	f.Provider, f.KVM, f.KVMOpen = domain.ProviderKube, false, false
	if stop := f.Stopping(); len(stop) != 0 {
		t.Errorf("kube without kvm stops for %v, want nothing", stop)
	}
	if short := f.Short(); len(short) != 0 {
		t.Errorf("kube without kvm is short of %v, want nothing", short)
	}
}

func TestAKubeHostSkipsTheNeedsOfADockerHostAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	f := fitHostFacts()
	f.Provider = domain.ProviderKube
	f.Rootless, f.KVMOpen, f.UserManager, f.Linger = true, false, false, false
	f.Runners = []string{"moor-runner-x.service"}
	var needs []string
	for _, l := range f.Lines() {
		needs = append(needs, l.Need)
	}
	want := []string{"Docker", "/dev/kvm", "/dev/net/tun", "free swap", "processors"}
	if !slices.Equal(needs, want) {
		t.Fatalf("kube needs %v, want %v", needs, want)
	}
	if got := f.Summary(); got != "It can run tasks and lacks nothing the check reads." {
		t.Errorf("kube summary %q", got)
	}
	d := fitHostFacts()
	d.Linger = false
	if !slices.Contains(d.Short(), "linger") {
		t.Errorf("a Docker host lost its linger need")
	}
}

func TestFactsFromARunnerThatSendsNeitherSleepKeepsNorWarmAreADockerHosts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in               string
		provider         string
		sleepKeeps, warm bool
	}{
		{`{"docker":""}`, "", true, true},
		{`{"docker":"","sleep_keeps":false,"warm":false,"provider":"kube"}`, "kube", false, false},
		{`{"warm":false}`, "", true, false},
	} {
		var f domain.HostFacts
		if err := json.Unmarshal([]byte(c.in), &f); err != nil {
			t.Fatal(err)
		}
		if f.Provider != c.provider || f.SleepKeeps != c.sleepKeeps || f.Warm != c.warm {
			t.Errorf("%s read as %+v", c.in, f)
		}
	}
	b, _ := json.Marshal(domain.HostFacts{})
	if !strings.Contains(string(b), `"warm":false`) || strings.Contains(string(b), "provider") {
		t.Errorf("marshalled %s: warm false must be sent, an empty provider not", b)
	}
}
