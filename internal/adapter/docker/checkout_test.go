package docker

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// seedSource makes a repository inside the Box to check out from, so the checkout needs no network.
const seedSource = `set -e; rm -rf /tmp/src.git /tmp/seed; git init -q --bare -b main /tmp/src.git; git init -q -b main /tmp/seed
cd /tmp/seed; echo one > app.txt; git add app.txt; git -c user.email=seed@example.org -c user.name=seed commit -qm one
git push -q /tmp/src.git main; git rev-parse --short=12 HEAD`

var source = Checkout{URL: "file:///tmp/src.git", Host: "forge.example"}

// checkoutOnce checks the repository out, then shows a second checkout keeps work in progress and says the same.
func checkoutOnce(t *testing.T, d *Docker, task domain.TaskID) string {
	box := d.name(task, string(Box))
	head := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", seedSource)
	co, err := d.Checkout(context.Background(), task, domain.MainBox, source)
	got := co.What
	if err != nil || got != "main at "+head || len(co.Head) != 40 || !strings.HasPrefix(co.Head, head) {
		t.Fatalf("checkout gave %+v, %v, want main at %s and its whole hash", co, err, head)
	}
	if owner := sh(t, "docker", "exec", box, "stat", "-c", "%u", "/workspace/app.txt"); owner != DefaultBoxUID {
		t.Fatalf("the checked-out file is owned by %s, want the Box user %s", owner, DefaultBoxUID)
	}
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "echo work >> /workspace/app.txt")
	checkoutKept(t, d, task, got)
	return got
}

// checkoutKept shows a repeated checkout changes nothing and gives what the first one checked out.
func checkoutKept(t *testing.T, d *Docker, task domain.TaskID, first string) {
	co, err := d.Checkout(context.Background(), task, domain.MainBox, source)
	again := co.What
	if err != nil || again != first || len(co.Head) != 40 {
		t.Fatalf("a repeated checkout gave %q, %v, want %q", again, err, first)
	}
	if work := sh(t, "docker", "exec", d.name(task, string(Box)), "cat", "/workspace/app.txt"); work != "one\nwork" {
		t.Fatalf("the work tree after a repeated checkout holds %q", work)
	}
}

func TestACheckoutTheProxyRefusedForLackOfAForgeGrantFailsWithTheFourLines(t *testing.T) {
	stderr := "Cloning into '/workspace'...\n" + "remote: moor refused git clone https://github.com/o/r.git\nremote: forge github.com/o/r: task spec a declares no forge permissions, so it cannot read o/r\nremote: Narrowest line: task spec permissions.forge: [read]\nremote: Propose it with the propose tool. List every refusal in this task: the refused tool\nfatal: unable to access 'https://github.com/o/r.git/': The requested URL returned error: 403\n"
	want := "moor refused git clone https://github.com/o/r.git\n" +
		"forge github.com/o/r: task spec a declares no forge permissions, so it cannot read o/r\n" +
		"Narrowest line: task spec permissions.forge: [read]\n" +
		"Propose it with the propose tool. List every refusal in this task: the refused tool"
	if got := checkoutFailure(stderr); got != want {
		t.Errorf("failure:\n%s\nwant:\n%s", got, want)
	}
}
