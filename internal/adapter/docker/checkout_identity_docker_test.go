package docker

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATasksBoxCommitsAsTheStarterItsCheckoutNamed(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "ident", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}); err != nil {
		t.Fatalf("up: %v", err)
	}
	box := d.name(key.Task, string(Box))
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", seedSource)
	c := source
	c.Name, c.Email = "kai-w", "1234567+kai-w@users.noreply.github.com"
	if _, err := d.Checkout(context.Background(), key.Task, domain.MainBox, c); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"user.name": c.Name, "user.email": c.Email} {
		if got := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "-C", "/workspace", "config", key); got != want {
			t.Errorf("git config %s answers %q, want %q", key, got, want)
		}
	}
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "-C", "/workspace", "commit", "--allow-empty", "-qm", "x")
	if got := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "git", "-C", "/workspace", "log", "-1", "--format=%an <%ae>"); got != c.Name+" <"+c.Email+">" {
		t.Errorf("the commit's author is %q", got)
	}
}
