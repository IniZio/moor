package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func wantedClaim(wanted string) string {
	return strings.Replace(podItem("PersistentVolumeClaim", "t1", "2", "1", false), `"moor.task"`, `"moor.pod":"`+wanted+`","moor.task"`, 1)
}

type told struct {
	fence         wire.Fence
	phase, detail string
}

func listTaken(t *testing.T, f *podFake) (runner.Held, told) {
	t.Helper()
	notes := make(chan told, 1)
	f.p.TellNotes(func(fence wire.Fence, phase, detail string) { notes <- told{fence, phase, detail} })
	held, err := f.p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("held %+v, want the taken launch", held)
	}
	select {
	case n := <-notes:
		for f.p.bringing("t1") {
			time.Sleep(10 * time.Millisecond)
		}
		return held[0], n
	case <-time.After(10 * time.Second):
		t.Fatalf("no note; calls\n%s", f.log(t))
	}
	return runner.Held{}, told{}
}

func TestPodHostListMakesAgainAPodTheClusterTook(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if err := os.WriteFile(filepath.Join(f.dir, "wake.json"), []byte(`{"restored":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.held = []runner.Held{heldParts("t1", "boxproxy", "exited", "relay", "exited", "box", "exited", "desk", runner.Missing)}
	held, n := listTaken(t, f)
	for _, p := range held.Parts {
		if p.State != "restarting" {
			t.Fatalf("part %+v, want restarting while the pod comes back", p)
		}
	}
	if n != (told{wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.PhaseMoved, "processes kept"}) {
		t.Fatalf("told %+v", n)
	}
	want := "create Pod\nwait\nexec moor-t1\nforward\ndocker start t1\ndocker revive t1 held \n"
	if got := f.log(t); got != want {
		t.Fatalf("calls\n%s\nwant\n%s", got, want)
	}
}

func TestPodHostTakenPodTellsWhyItsProcessesRestarted(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if err := os.WriteFile(filepath.Join(f.dir, "wake.json"), []byte(`{"restored":false,"reason":"snapshot abandoned for time"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, n := listTaken(t, f); n.detail != "processes restarted: snapshot abandoned for time" {
		t.Fatalf("told %+v", n)
	}
}

func TestPodHostTakenPodTheKernelKilledForMemorySaysSo(t *testing.T) {
	pod := strings.Replace(podItem("Pod", "t1", "2", "1", false), `"phase":"Running"`, `"phase":"Failed","containerStatuses":[{"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]`, 1)
	f := newPodFake(t, podObjects(wantedClaim("up"), pod))
	if _, n := listTaken(t, f); n.detail != "processes restarted: the pod ran out of memory" {
		t.Fatalf("told %+v", n)
	}
}

func TestPodHostTakenBoxhostPodKeptNoProcess(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	if _, n := listTaken(t, f); n.detail != "processes restarted" {
		t.Fatalf("told %+v", n)
	}
}

func TestPodHostTakenTaskPodLeavesItsDeskToTheRevive(t *testing.T) {
	f := newPodFake(t, podObjects(wantedClaim("up")))
	f.held = []runner.Held{heldParts("t1", "box", "exited", "desk", "exited")}
	listTaken(t, f)
	if got := f.log(t); strings.Contains(got, "revive") {
		t.Fatalf("calls\n%s\nwant the desk left for the portal's revive", got)
	}
}

func TestPodHostListLeavesAPodMoorDeleted(t *testing.T) {
	for _, claim := range []string{wantedClaim("down"), podItem("PersistentVolumeClaim", "t1", "2", "1", false)} {
		f := newPodFake(t, podObjects(claim))
		held, err := f.p.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(held) != 1 || held[0].Parts[0].State != runner.Missing {
			t.Fatalf("held %+v, want asleep", held)
		}
		time.Sleep(50 * time.Millisecond)
		if got := f.log(t); got != "" {
			t.Fatalf("a slept pod made calls\n%s", got)
		}
	}
}

func TestPodHostListMakesAgainAFailedPod(t *testing.T) {
	failed := strings.Replace(podItem("Pod", "t1", "2", "1", false), `"phase":"Running"`, `"phase":"Failed"`, 1)
	f := newPodFake(t, podObjects(failed, wantedClaim("up")))
	listTaken(t, f)
	if got := f.log(t); !strings.HasPrefix(got, "delete pod moor-t1\nwait\n") {
		t.Fatalf("calls\n%s\nwant the failed pod deleted first", got)
	}
}
