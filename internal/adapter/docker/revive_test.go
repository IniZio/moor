package docker

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// upForRevive brings a task up with its Box and gives it, its spec and the id of each part.
func upForRevive(t *testing.T) (*Docker, Spec, map[Part]string) {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	spec := Spec{Key: Key{Task: "t1", Run: 1, Gen: 1}, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", TaskToken: "task.t"}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: "t1", Run: 99, Gen: 99}) })
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatalf("up: %v", err)
	}
	return d, spec, ids(t, d)
}

// stopAll stops every part of the task as a reboot does.
func stopAll(t *testing.T, d *Docker, task string) {
	t.Helper()
	args := []string{"stop"}
	for _, p := range parts {
		args = append(args, d.name(domain.TaskID(task), string(p)))
	}
	sh(t, "docker", args...)
	tasks, err := d.List(context.Background())
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list: %v, %+v", err, tasks)
	}
	for _, c := range tasks[0].Containers {
		if c.Running {
			t.Fatalf("%s still runs after docker stop", c.Name)
		}
	}
}

// objects are the names of the task's containers, networks and volumes with each container's id.
func objects(t *testing.T, prefix string) string {
	t.Helper()
	return sh(t, "docker", "ps", "-a", "--no-trunc", "--format", "{{.ID}} {{.Names}} {{.State}}", "--filter", "name="+prefix) + "\n" +
		sh(t, "docker", "network", "ls", "--format", "{{.Name}}", "--filter", "name="+prefix) + "\n" +
		sh(t, "docker", "volume", "ls", "--format", "{{.Name}}", "--filter", "name="+prefix)
}

// reviveKeeps revives the task and fails the test unless the same containers as first run after it.
func reviveKeeps(t *testing.T, d *Docker, revive Spec, first map[Part]string) {
	t.Helper()
	if err := d.Up(context.Background(), revive); err != nil {
		t.Fatalf("revive: %v", err)
	}
	if again := ids(t, d); !equal(first, again) {
		t.Fatalf("containers changed: %v then %v", first, again)
	}
}

func TestAReviveStartsEveryStoppedPartAgainAsItWas(t *testing.T) {
	t.Parallel()
	d, spec, first := upForRevive(t)
	revive := spec
	revive.Revive = true
	desk := d.name("t1", string(Desk))
	t.Run("a revive of a task that runs changes nothing", func(t *testing.T) { reviveKeeps(t, d, revive, first) })
	sh(t, "docker", "exec", desk, "sh", "-c", `echo kept > "$HOME/revive-marker"`)
	stopAll(t, d, "t1")
	reviveKeeps(t, d, revive, first)
	if got := sh(t, "docker", "exec", desk, "sh", "-c", `cat "$HOME/revive-marker"`); got != "kept" {
		t.Fatalf("the desk's own file after the revive: %q, want kept", got)
	}
	if out, err := inBox(d, "t1", "echo through"); err != nil || out != "through" {
		t.Fatalf("the desk reaches the revived Box: %q, %v", out, err)
	}
	t.Run("the same revive sent twice changes nothing", func(t *testing.T) { reviveKeeps(t, d, revive, first) })
}

func TestAReviveWithAPartGoneFailsNamingItAndRemovesNothing(t *testing.T) {
	t.Parallel()
	d, spec, first := upForRevive(t)
	ctx := context.Background()
	stopAll(t, d, "t1")
	sh(t, "docker", "rm", d.name("t1", string(Relay)))
	before := objects(t, d.cfg.Prefix)
	revive := spec
	revive.Revive = true
	err := d.Up(ctx, revive)
	if err == nil || !strings.Contains(err.Error(), "the relay container is gone") {
		t.Fatalf("a revive with the relay removed: %v, want it named gone", err)
	}
	if after := objects(t, d.cfg.Prefix); after != before {
		t.Fatalf("the failed revive changed the task's objects:\n%s\nthen\n%s", before, after)
	}
	t.Run("an Up without Revive removes the stopped parts and makes every part anew", func(t *testing.T) {
		if err := d.Up(ctx, spec); err != nil {
			t.Fatal(err)
		}
		for p, id := range ids(t, d) {
			if id == first[p] {
				t.Errorf("%s kept its container %s, want it made anew", p, id)
			}
		}
	})
}
