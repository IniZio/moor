package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func TestATaskWhosePodNoNodeTakesWaitsWithTheSchedulersReason(t *testing.T) {
	const why = "0/3 nodes are available: 3 Insufficient memory."
	pod := strings.Replace(podItem("Pod", "t1", "2", "1", false), `"conditions":[`, `"conditions":[{"type":"PodScheduled","status":"False","message":"`+why+`"},`, 1)
	f := newPodFake(t, podObjects(pod, podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := os.WriteFile(filepath.Join(f.dir, "unready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var notes []string
	b := runner.Box{Fence: wire.Fence{Task: "t1", Run: 2, Gen: 1}, Note: func(phase, detail string) { notes = append(notes, phase+": "+detail) }}
	err := f.p.Up(context.Background(), b)
	if !errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
		t.Fatalf("the start answered %v, want busy, which the portal sends again", err)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], domain.PhaseQueuedForMachine) || !strings.Contains(notes[0], why) {
		t.Errorf("the task was told %q, want the scheduler's reason once", notes)
	}
	if err := os.Remove(filepath.Join(f.dir, "unready")); err != nil {
		t.Fatal(err)
	}
	if err := f.p.Up(context.Background(), b); err != nil {
		t.Errorf("the start sent again once a node had room: %v", err)
	}
}

func TestAWakeNoNodeHasRoomForLeavesNoPodBehind(t *testing.T) {
	const why = "0/3 nodes are available: 3 Insufficient memory."
	pod := strings.Replace(podItem("Pod", "t1", "2", "1", false), `"conditions":[`, `"conditions":[{"type":"PodScheduled","status":"False","message":"`+why+`"},`, 1)
	f := newPodFake(t, podObjects(pod, podItem("PersistentVolumeClaim", "t1", "2", "1", false)))
	if err := os.WriteFile(filepath.Join(f.dir, "unready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.p.StartBox(context.Background(), wire.Fence{Task: "t1", Run: 2, Gen: 1}, domain.MainBox, nil, nil)
	var we *wire.Error
	if !errors.As(err, &we) || !we.IsNoRoom() || !strings.Contains(we.Msg, why) {
		t.Fatalf("the wake answered %v, want no room with the scheduler's reason", err)
	}
	if got := f.log(t); !strings.HasSuffix(got, "delete pod moor-t1\n") || strings.Contains(got, "delete pvc") {
		t.Errorf("calls\n%s\nwant the pod deleted and its claim kept", got)
	}
}

func TestOnlyADockerHostCountsRoomByBox(t *testing.T) {
	if p := (hostProbe{provider: domain.ProviderKube}); p.read(context.Background()).RoomByBox {
		t.Error("a task pod reserves its room from the start, yet the host says only Boxes take it")
	}
	if p := (hostProbe{dev: t.TempDir(), processors: 4}); !p.read(context.Background()).RoomByBox {
		t.Error("a Docker host does not say that only Boxes take room")
	}
}

func TestAClusterRunnerSaysItsOwnNodeIsNotWhereTasksRun(t *testing.T) {
	for provider, want := range map[string]bool{providerDocker: false, providerKube: true} {
		o, err := parse(required())
		if err != nil {
			t.Fatal(err)
		}
		o.provider = provider
		g := newRig(t)
		if got := o.config(g.portal.Agent(), g.host, sessions{connect: g.desks.connect}).TasksElsewhere; got != want {
			t.Errorf("-provider %s says tasks run elsewhere: %v", provider, got)
		}
	}
}
