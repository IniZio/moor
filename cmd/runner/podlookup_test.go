package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/wire"
)

func TestALookupReadsOnlyThePodItsTaskRunsIn(t *testing.T) {
	f := newPodFake(t, podObjects(podItem("Pod", "b1", "1", "1", true)))
	f.held = []runner.Held{heldParts("b1", "box", "running"), heldParts("t7", "desk", "running")}
	f.p.setOwner("t7", "b1")
	got, err := f.p.Lookup(context.Background(), "t7")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Fence != (wire.Fence{Task: "t7", Run: 2, Gen: 1}) {
		t.Fatalf("looked up %+v, want the tasks of the Box's pod t7 runs in", got)
	}
	if asked, _ := os.ReadFile(filepath.Join(f.dir, "get")); !strings.Contains(string(asked), "moor.task=b1 ") {
		t.Errorf("asked the cluster for %q, want b1's pod alone", asked)
	}
}
