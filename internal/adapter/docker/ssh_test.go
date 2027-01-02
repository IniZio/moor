package docker

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// TestBoxSSH reaches the Box's own SSH server through Docker.SSH, the runner's Host.SSH, twice with one person's key,
// which the Box's authorised keys then hold once beside the task's.
func TestBoxSSH(t *testing.T) {
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "sshk", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	const pub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	for i := range 2 {
		sshBanner(t, d, key.Task, pub, i)
	}
	out, err := exec.Command("docker", "exec", d.name(key.Task, string(Box)), "sh", "-c",
		"grep -cxF '"+pub+"' $HOME/.ssh/authorized_keys; wc -l <$HOME/.ssh/authorized_keys").CombinedOutput()
	if got := strings.Fields(string(out)); err != nil || len(got) != 2 || got[0] != "1" || got[1] != "2" {
		t.Fatalf("the authorised keys hold the person's key and all keys as %q %v, want 1 and 2", out, err)
	}
}

// sshBanner connects once and reads the SSH server's first line.
func sshBanner(t *testing.T, d *Docker, task domain.TaskID, pub string, i int) {
	t.Helper()
	s, err := d.SSH(context.Background(), task, domain.MainBox, pub, false)
	if err != nil {
		t.Fatalf("ssh %d: %v", i, err)
	}
	defer func() { _ = s.Close() }()
	banner, err := bufio.NewReader(s).ReadString('\n')
	if err != nil || !strings.HasPrefix(banner, "SSH-2.0-") {
		t.Fatalf("ssh %d: the Box's SSH server said %q %v", i, banner, err)
	}
}
