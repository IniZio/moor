package main

import (
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func TestTheCPUFloorDefaultsToTwoAndTakesAFlagOrItsVariable(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(goodEnv()))
	if err != nil || c.cpuFloor != 2 {
		t.Fatalf("default cpu floor = %v, %v", c.cpuFloor, err)
	}
	e := goodEnv()
	e["PORTAL_CPU_FLOOR"] = "0"
	if c, err = parseConfig(nil, env(e)); err != nil || c.cpuFloor != 0 {
		t.Fatalf("cpu floor from the variable = %v, %v", c.cpuFloor, err)
	}
	if c, err = parseConfig([]string{"-cpu-floor", "4"}, env(e)); err != nil || c.cpuFloor != 4 {
		t.Fatalf("cpu floor from the flag = %v, %v", c.cpuFloor, err)
	}
}

func TestACPUFloorThatIsNotAWholeNumberOfZeroOrMoreIsRefused(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"-1", "1.5", "two"} {
		if _, err := parseConfig([]string{"-cpu-floor", bad}, env(goodEnv())); err == nil {
			t.Errorf("cpu floor %q was accepted", bad)
		}
	}
}

// busyStat is a /proc/stat of 4 processors that spends each read as 400 jiffies, 100 of them idle: one processor free.
// The count it returns is how many reads were made, so a test can wait until the runner has two samples.
func busyStat() (read func() (string, error), reads *atomic.Int64) {
	reads = new(atomic.Int64)
	return func() (string, error) {
		i := reads.Add(1)
		s := fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\n", 300*i, 100*i)
		for c := range 4 {
			s += fmt.Sprintf("cpu%d 1 1 1 1 1 0 0 0 0 0\n", c)
		}
		return s, nil
	}, reads
}

// startOnBusyHost starts a task on a portal built with the cpu floor the environment gives, and a machine whose host
// has one processor free, after the runner has sampled the host enough to say so.
func startOnBusyHost(t *testing.T, e map[string]string) (*replica, domain.TaskID) {
	t.Helper()
	c, err := parseConfig(nil, env(e))
	if err != nil {
		t.Fatal(err)
	}
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", func(cfg *config) { cfg.cpuFloor = c.cpuFloor })
	p.withRepos()
	m := enrol(t, p, "host-a")
	var reads *atomic.Int64
	m.cpuStat, reads = busyStat()
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	eventually(t, "the runner sampled its host", func() bool { return reads.Load() >= 4 })
	return p, p.startTask("Fix the checkout")
}

func TestATaskWaitsForProcessorsOnAHostWithOneFreeUnderTheDefaultFloor(t *testing.T) {
	t.Parallel()
	p, id := startOnBusyHost(t, goodEnv())
	want := domain.NoteText(domain.PhaseLowCPU, "host-a has under 2 processors free")
	eventually(t, "the low-processor note", func() bool { return slices.Contains(notesOf(t, p, id, ""), want) })
	_, db := p.tasks()
	if got, _ := db.Load(t.Context(), id); got.State != domain.Queued {
		t.Fatalf("the task is %s on a host with one processor free, want queued", got.State)
	}
}

func TestATaskStartsOnAHostWithOneFreeWhenThePortalIsToldToHoldNoneForProcessors(t *testing.T) {
	t.Parallel()
	e := goodEnv()
	e["PORTAL_CPU_FLOOR"] = "0"
	p, id := startOnBusyHost(t, e)
	_, db := p.tasks()
	eventually(t, "the task running", stateIs(t, db, id, domain.Running))
	if got := notesOf(t, p, id, domain.PhaseLowCPU); len(got) != 0 {
		t.Fatalf("the task has low-processor notes %q under a floor of zero", got)
	}
}
