package runner

import (
	"fmt"
	"math"
	"testing"
)

// statOf is a /proc/stat of procs processors whose aggregate line holds the given jiffies.
func statOf(user, nice, system, idle, iowait, procs int) string {
	s := fmt.Sprintf("cpu  %d %d %d %d %d 0 0 0 0 0\n", user, nice, system, idle, iowait)
	for i := range procs {
		s += fmt.Sprintf("cpu%d 1 1 1 1 1 0 0 0 0 0\n", i)
	}
	return s + "intr 1 2 3\nctxt 9\n"
}

func TestCPUTimesCountIdleIowaitAndNiceAsFreeAndEachCPULineAsAProcessor(t *testing.T) {
	got, err := cpuTimesOf(statOf(100, 20, 30, 40, 10, 4))
	if err != nil {
		t.Fatal(err)
	}
	if got.free != 70 || got.total != 200 || got.procs != 4 {
		t.Fatalf("got free %d of %d on %d processors, want 70 of 200 on 4", got.free, got.total, got.procs)
	}
}

func TestCPUTimesRefuseATextWithNoAggregateLine(t *testing.T) {
	for _, in := range []string{"", "intr 1 2\n", "cpu  1 2\ncpu0 1 2\n", "cpu  a b c d e\n"} {
		if _, err := cpuTimesOf(in); err == nil {
			t.Errorf("%q read as a /proc/stat", in)
		}
	}
}

func TestFreeProcessorsAreKnownOnlyFromTwoSamples(t *testing.T) {
	var w cpuWindow
	if _, ok := w.free(); ok {
		t.Fatal("free processors known with no sample")
	}
	first, _ := cpuTimesOf(statOf(100, 0, 0, 100, 0, 4))
	w.add(first)
	if _, ok := w.free(); ok {
		t.Fatal("free processors known from one sample")
	}
	// Over the window 400 jiffies pass, 100 of them nice and 100 idle, so half of 4 processors are free for a task.
	second, _ := cpuTimesOf(statOf(300, 100, 0, 200, 0, 4))
	w.add(second)
	got, ok := w.free()
	if !ok || math.Abs(got-2) > 1e-9 {
		t.Fatalf("free processors %v, %v; want 2, true", got, ok)
	}
}

func TestFreeProcessorsAreTheLastIntervalNotTheHostsWholeLife(t *testing.T) {
	var w cpuWindow
	for _, s := range []string{statOf(0, 0, 0, 1000, 0, 4), statOf(1000, 0, 0, 1000, 0, 4), statOf(2000, 0, 0, 1000, 0, 4)} {
		c, _ := cpuTimesOf(s)
		w.add(c)
	}
	if got, ok := w.free(); !ok || got != 0 {
		t.Fatalf("free processors %v, %v; want 0, true for a fully busy last interval", got, ok)
	}
}

func TestFreeProcessorsAreUnknownWhenNoTimePassedOrACounterWentBack(t *testing.T) {
	a, _ := cpuTimesOf(statOf(100, 0, 0, 100, 0, 4))
	for name, b := range map[string]string{"same": statOf(100, 0, 0, 100, 0, 4), "back": statOf(50, 0, 0, 50, 0, 4)} {
		var w cpuWindow
		w.add(a)
		c, _ := cpuTimesOf(b)
		w.add(c)
		if got, ok := w.free(); ok {
			t.Errorf("%s: free processors known as %v", name, got)
		}
	}
}
