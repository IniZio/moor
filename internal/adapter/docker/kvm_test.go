package docker

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// openKVM opens /dev/kvm read-write as the Box's user, once as exec runs and once in the user namespace the agent's
// shells enter.
const openKVM = `python3 -c "open('/dev/kvm','r+b')" && nsenter -U --preserve-credentials -t "$(cat /run/user/$(id -u)/docker.pid)" python3 -c "open('/dev/kvm','r+b')"`

func TestEveryBoxOpensKVMAsItsUserAndKeepsItAfterAWake(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "kvm", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}
	if err := d.Up(ctx, spec); err != nil {
		t.Fatal(err)
	}
	opens := func(box string) (string, error) {
		return d.run(ctx, "exec", d.name(key.Task, box), "sh", "-c", "id -u && "+openKVM)
	}
	if out, err := opens("box"); err != nil {
		t.Fatalf("the Box could not open /dev/kvm as its user: %v %s", err, out)
	} else {
		t.Logf("Box: uid %s opened /dev/kvm in exec and in the agent's namespace", out)
	}
	if err := d.StopBox(ctx, key, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil {
		t.Fatal(err)
	}
	if out, err := opens("box"); err != nil {
		t.Fatalf("the woken Box could not open /dev/kvm as its user: %v %s", err, out)
	}
}
