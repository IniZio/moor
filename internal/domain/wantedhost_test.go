package domain_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskStartsOnTheHostItPreparesElseTheOneItAsksForElseTheDefault(t *testing.T) {
	prepares := &domain.Prepare{Machine: "m1"}
	for name, c := range map[string]struct {
		t    domain.Task
		def  domain.RunnerID
		host domain.RunnerID
		why  domain.HostWhy
	}{
		"prepares":   {domain.Task{Prepare: prepares}, "m3", "m1", domain.HostPrepared},
		"asks":       {domain.Task{Host: "m2"}, "m3", "m2", domain.HostAsked},
		"default":    {domain.Task{}, "m3", "m3", domain.HostDefault},
		"no default": {domain.Task{}, "", "", ""},
	} {
		if host, why := c.t.WantedHost(c.def); host != c.host || why != c.why {
			t.Errorf("%s: %q as %q, want %q as %q", name, host, why, c.host, c.why)
		}
	}
}

func TestATaskForOneHostWaitsAsThatHostAloneSays(t *testing.T) {
	room := &domain.Room{Slots: 1}
	away := domain.Machine{ID: "m3", Name: "away", PubKey: []byte("k"), HeardAt: waitNow.Add(-time.Hour)}
	ms := []domain.Machine{roomed("m1", room), roomed("m2", room), away}
	place := saying(map[domain.RunnerID]*domain.PlaceVerdict{"m2": verdict(domain.WaitSlotsTaken, "9")})
	full := domain.Wait{Kind: domain.WaitSlotsTaken, Busy: ids("m2"), Holders: []domain.TaskID{"9"}, Only: "m2", Why: domain.HostAsked}
	for name, c := range map[string]struct {
		host domain.RunnerID
		want domain.Wait
	}{
		"any":     {"", domain.Wait{}},
		"free":    {"m1", domain.Wait{}},
		"full":    {"m2", full},
		"away":    {"m3", domain.Wait{Kind: domain.WaitOtherMachine, Machines: ids("m3"), Only: "m3", Why: domain.HostAsked}},
		"removed": {"gone", domain.Wait{Kind: domain.WaitOtherMachine, Machines: ids("gone"), Only: "gone", Why: domain.HostAsked}},
	} {
		if got := (domain.Task{ID: "t", Host: c.host}).QueuedWait(ms, waitNow, place); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	ms[1].Default = true
	full.Why = domain.HostDefault
	if got := (domain.Task{ID: "t"}).QueuedWait(ms, waitNow, place); !reflect.DeepEqual(got, full) {
		t.Errorf("with the default full: %+v, want %+v", got, full)
	}
}

func TestOnlyAJoinedHostIsNamedByItsNameOrId(t *testing.T) {
	ms := []domain.Machine{{ID: "m1", Name: "build-1"}, {ID: "m2", Name: "build-2", RevokedAt: waitNow}, {ID: "m3"}}
	for ref, want := range map[string]string{
		"build-1": "", "m1": "", "build-2": "Host build-2 was revoked.",
		"m3": "There is no host m3. The hosts are build-1.", "nope": "There is no host nope. The hosts are build-1.",
	} {
		m, err := domain.HostNamed(ms, ref)
		if want == "" && (err != nil || m.ID != "m1") || want != "" && (err == nil || err.Error() != want) {
			t.Errorf("%s: %s, %v, want %q", ref, m.ID, err, want)
		}
	}
}

func TestARetryAsksForTheSameHost(t *testing.T) {
	if got := (domain.Task{ID: "1", Host: "m2"}).Again("2", "ann"); got.Host != "m2" {
		t.Errorf("the retry asks for %q, want m2", got.Host)
	}
}
