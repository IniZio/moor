package domain_test

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func gib(n uint64) *uint64 {
	v := n << 30
	return &v
}

func TestEvictLongestAsleep(t *testing.T) {
	floors := domain.HostFloors{Swap: 6 << 30, Memory: 4 << 30}
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	asleep := []domain.Sleeper{
		{Task: "newer", Since: at.Add(2 * time.Hour)},
		{Task: "oldest", Since: at},
		{Task: "middle", Since: at.Add(time.Hour)},
	}
	cases := []struct {
		name   string
		free   domain.HostFree
		asleep []domain.Sleeper
		want   domain.TaskID
	}{
		{"over both floors", domain.HostFree{Swap: gib(10), Memory: 8 << 30}, asleep, ""},
		{"exactly at both floors", domain.HostFree{Swap: gib(6), Memory: 4 << 30}, asleep, ""},
		{"under the swap floor", domain.HostFree{Swap: gib(5), Memory: 8 << 30}, asleep, "oldest"},
		{"under the memory floor", domain.HostFree{Swap: gib(10), Memory: 3 << 30}, asleep, "oldest"},
		{"under both floors names one Box, not two", domain.HostFree{Swap: gib(0), Memory: 1 << 30}, asleep, "oldest"},
		{"a host with no swap is under the swap floor", domain.HostFree{Swap: gib(0), Memory: 8 << 30}, asleep, "oldest"},
		{"a runner that tells no swap is never short of swap", domain.HostFree{Memory: 8 << 30}, asleep, ""},
		{"a runner that tells no swap is still short of memory", domain.HostFree{Memory: 3 << 30}, asleep, "oldest"},
		{"nothing asleep, short of both", domain.HostFree{Swap: gib(0), Memory: 0}, nil, ""},
	}
	for _, c := range cases {
		got, ok := domain.EvictLongestAsleep(c.free, floors, c.asleep)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: EvictLongestAsleep = %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
}

func TestEvictLongestAsleepTakesAnUnknownSleepTimeFirst(t *testing.T) {
	floors := domain.HostFloors{Swap: 6 << 30, Memory: 4 << 30}
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	got, ok := domain.EvictLongestAsleep(domain.HostFree{Swap: gib(1), Memory: 8 << 30}, floors, []domain.Sleeper{{Task: "dated", Since: at}, {Task: "undated"}})
	if !ok || got != "undated" {
		t.Fatalf("EvictLongestAsleep = %q, %v; want the Box with no known sleep time", got, ok)
	}
}

func TestBoxStatesOfAsleep(t *testing.T) {
	rows := []domain.EventRow{
		boxRow(t, 1, `{"state":"starting"}`), boxRow(t, 2, `{"state":"ready"}`),
		boxRow(t, 3, `{"name":"phone","state":"ready"}`), boxRow(t, 4, `{"state":"asleep","detail":"24 MB in memory"}`),
	}
	got := domain.BoxStatesOf(rows)
	if len(got) != 2 || got[0].State != domain.BoxAsleep || got[0].Detail != "24 MB in memory" || got[1].State != domain.BoxReady {
		t.Fatalf("BoxStatesOf = %+v, want main asleep and phone ready", got)
	}
	if s, ok := domain.BoxStateOf(rows); !ok || s != domain.BoxAsleep {
		t.Fatalf("BoxStateOf = %q, %v, want asleep", s, ok)
	}
}

func TestBoxStateMade(t *testing.T) {
	for s, want := range map[domain.BoxState]bool{
		domain.BoxReady: true, domain.BoxStopped: true, domain.BoxAsleep: true,
		domain.BoxStarting: false, domain.BoxFailed: false, "": false,
	} {
		if got := s.Made(); got != want {
			t.Errorf("%q.Made() = %v, want %v", s, got, want)
		}
	}
}
