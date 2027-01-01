package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A Box that is not ready answers box-ready with its exit status alone, and explains itself only when asked: the
// explanation starts about ten processes, and the runner probes four times a second while the machine may be short of CPU.
func TestAnUnreadyBoxIsCheckedInSilenceUntilAskedToExplain(t *testing.T) {
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := Key{Task: "quiet", Run: 1, Gen: 1}
	portal, _ := fakePortal(t)
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	box := d.name(key.Task, string(Box))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	up := make(chan error, 1)
	go func() {
		up <- d.Up(ctx, Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Images: Images{Box: heldDesktopImage(t, cfg.Prefix)}})
	}()
	for ctx.Err() == nil && exec.CommandContext(ctx, "docker", "exec", box, "docker", "--host", "unix:///run/user/"+DefaultBoxUID+"/docker.sock", "version").Run() != nil {
		time.Sleep(200 * time.Millisecond)
	}
	out, err := exec.Command("docker", "exec", box, "box-ready").CombinedOutput()
	if err == nil || len(out) != 0 {
		t.Errorf("box-ready of a Box with its desktop held says %q (%v), want no output and a failure", out, err)
	}
	if out, _ := exec.Command("docker", "exec", "-e", explainEnv, box, "box-ready").CombinedOutput(); !strings.Contains(string(out), "desktop-ready is missing") {
		t.Errorf("box-ready asked to explain says %q, want it to name the missing desktop", out)
	}
	const ten = "s=$(date +%s%N); for i in 1 2 3 4 5 6 7 8 9 10; do box-ready >/dev/null 2>&1; done; echo $((($(date +%s%N)-s)/1000000))"
	quiet, _ := exec.Command("docker", "exec", box, "sh", "-c", ten).Output()
	asked, _ := exec.Command("docker", "exec", "-e", explainEnv, box, "sh", "-c", ten).Output()
	t.Logf("10 unready probes of box-ready take %sms, and %sms when each is asked to explain", strings.TrimSpace(string(quiet)), strings.TrimSpace(string(asked)))
	wait, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	held := d.waitPart(wait, box, d.probe(Box))
	namesTheDesktop(t, held)
	t.Logf("the not-ready error of the held Box: %v", held)
	if err := exec.Command("docker", "exec", box, "touch", "/tmp/desktop-go").Run(); err != nil {
		t.Fatalf("release the desktop: %v", err)
	}
	if err := <-up; err != nil {
		t.Fatalf("up: %v", err)
	}
}
