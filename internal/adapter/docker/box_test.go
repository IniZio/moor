package docker

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// stopStart checks the agent names hosts, then stops the Box of a task that is up, finds it listed and stopped with the desk still up, then starts it and
// finds a file written before the stop and /etc/hosts still the agent's.
func stopStart(t *testing.T, d *Docker, k Key) {
	ctx := context.Background()
	rootInBox(t, d, k.Task)
	if out, err := inBox(d, k.Task, "echo kept > /workspace/.stopped-mark"); err != nil {
		t.Fatalf("write a mark: %v: %s", err, out)
	}
	stoppedTwice(t, d, k)
	started, err := d.StartBox(ctx, k, domain.MainBox)
	if err != nil || !started {
		t.Fatalf("start the stopped Box: %v, %v", started, err)
	}
	if out, err := inBox(d, k.Task, "cat /workspace/.stopped-mark && rm /workspace/.stopped-mark && docker info -f '{{.ServerVersion}}'"); err != nil {
		t.Fatalf("the started Box: %v: %s", err, out)
	}
	rootInBox(t, d, k.Task)
	if started, err := d.StartBox(ctx, k, domain.MainBox); err != nil || started {
		t.Fatalf("starting a running Box: %v, %v", started, err)
	}
}

func stoppedTwice(t *testing.T, d *Docker, k Key) {
	t.Helper()
	ctx := context.Background()
	for range 2 {
		if err := d.StopBox(ctx, k, domain.MainBox); err != nil {
			t.Fatalf("stop the Box, and again: %v", err)
		}
	}
	tasks, err := d.List(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list: %v, %d tasks", err, len(tasks))
	}
	for _, c := range tasks[0].Containers {
		if c.Running == (c.Part == Box) {
			t.Errorf("after the stop %s is %s", c.Part, c.State)
		}
	}
}
