package docker

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestADeskOnlyTaskChecksOutWithNoBoxAndItsLaterBoxKeepsTheWorkTree(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	h := historySource(t)
	key := Key{Task: "lz1", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	spec := Spec{Key: key, Portal: readPortal(t, h.host, "example-org/lib"), BoxToken: "box.t", DeskToken: "desk.t", NoBox: true}
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	assertParts(t, d, deskParts)
	c := Checkout{URL: h.url, Host: h.host, Commit: h.appTip}
	co, err := d.ReaderCheckout(context.Background(), key, Images{}, c)
	got := co.What
	if err != nil || !strings.HasSuffix(got, " at "+h.appTip[:12]) || co.Head != h.appTip {
		t.Fatalf("the reader checkout gave %+v, %v, want the tip %s", co, err, h.appTip)
	}
	deskReadsTip(t, d, key.Task)
	if err := d.StopBox(context.Background(), key, domain.MainBox); err != nil {
		t.Fatalf("stopping the Box of a task that has none: %v", err)
	}

	spec.NoBox = false
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	assertParts(t, d, parts)
	boxCo, err := d.Checkout(context.Background(), key.Task, domain.MainBox, c)
	again := boxCo.What
	if err != nil || again != got {
		t.Fatalf("the Box's checkout gave %q, %v, want the reader's %q kept", again, err, got)
	}
	box := d.name(key.Task, string(Box))
	rule := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "config", "--global", "--get-all", "url.http://"+h.host+"/.insteadOf")
	if !strings.Contains(rule, "git@"+h.host+":") {
		t.Fatalf("the Box user's git config has %q, want the SSH rewrite the checkout writes", rule)
	}
}

// deskReadsTip fails the test unless the desk reads the tip's files and the reader container is gone.
func deskReadsTip(t *testing.T, d *Docker, task domain.TaskID) {
	t.Helper()
	if text := sh(t, "docker", "exec", d.name(task, string(Desk)), "cat", "/workspace/data.txt", "/workspace/lib/lib.txt"); text != "second app text\nsecond lib text" {
		t.Fatalf("the desk reads %q in the work tree", text)
	}
	if left := sh(t, "docker", "ps", "-a", "-q", "--filter", "name="+d.name(task, reader)); left != "" {
		t.Fatalf("the reader container is left: %s", left)
	}
}

func TestADownOfATaskThatNeverHadABoxRemovesEverything(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	key := Key{Task: "lz2", Run: 1, Gen: 1}
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", NoBox: true}); err != nil {
		t.Fatal(err)
	}
	if err := d.Down(context.Background(), key); err != nil {
		t.Fatalf("down: %v", err)
	}
}

// assertParts fails the test unless the one task on the host runs exactly the parts want, with none missing.
func assertParts(t *testing.T, d *Docker, want []Part) {
	t.Helper()
	tasks, err := d.List(context.Background())
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list: %v, %d tasks", err, len(tasks))
	}
	var got []Part
	for _, c := range tasks[0].Containers {
		if c.Running {
			got = append(got, c.Part)
		}
	}
	if !sameParts(got, want) || len(tasks[0].Missing()) != 0 {
		t.Fatalf("the task runs %v and misses %v, want %v", got, tasks[0].Missing(), want)
	}
}

func sameParts(a, b []Part) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}
