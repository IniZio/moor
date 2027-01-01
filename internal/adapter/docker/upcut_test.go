package docker

import (
	"context"
	"strings"
	"testing"
)

// TestAnUpAfterTheBoxRestartedBeforeItsHostsWereWrittenWritesThemOnce stands in for a runner restart that cut a Box
// start after Docker started the Box and before the start wrote its hosts: a restart of the container leaves the
// Box running with the /etc/hosts Docker writes. The next Up, as the start asked again runs, brings the Box to what a
// whole start leaves, and an Up after that changes nothing.
func TestAnUpAfterTheBoxRestartedBeforeItsHostsWereWrittenWritesThemOnce(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "uc", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", EtcHosts: specHosts}
	if err := d.Up(ctx, spec); err != nil {
		t.Fatal(err)
	}
	box := d.name(key.Task, string(Box))
	sh(t, "docker", "restart", box)
	for range 2 {
		if err := d.Up(ctx, spec); err != nil {
			t.Fatalf("up again: %v", err)
		}
	}
	hosts := sh(t, "docker", "exec", box, "cat", "/etc/hosts")
	for _, line := range []string{"127.0.0.1 api.spec.test", "10.9.8.7 db.spec.test"} {
		if n := strings.Count("\n"+hosts+"\n", "\n"+line+"\n"); n != 1 {
			t.Errorf("%q is in /etc/hosts %d times, want once:\n%s", line, n, hosts)
		}
	}
	if owner := sh(t, "docker", "exec", box, "stat", "-c", "%u", "/etc/hosts", "/tmp"); owner != DefaultBoxUID+"\n"+DefaultBoxUID {
		t.Errorf("/etc/hosts and /tmp are owned by %q, want %s", owner, DefaultBoxUID)
	}
}
