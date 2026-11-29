package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// handWarmState commits a Box image with a marker file by hand, as a warm build would after setup.
func handWarmState(t *testing.T, prefix string) domain.WarmState {
	t.Helper()
	name, image := prefix+"-handwarm", prefix+"-warm:hand"
	sh(t, "docker", "run", "--name", name, "--entrypoint", "sh", testImages.Box, "-c", "echo warm > /home/rootless/warm-marker")
	sh(t, "docker", "commit", "--change", `ENTRYPOINT ["/usr/local/bin/box-entry.sh"]`, "--change", "CMD []", name, image)
	sh(t, "docker", "rm", name)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", image).CombinedOutput() })
	return domain.WarmState{Key: "hand", Image: image}
}

// upWarm starts a task whose Box starts from ws, and takes it down when the test ends.
func upWarm(t *testing.T, d *Docker, portal string, task domain.TaskID, ws domain.WarmState) string {
	t.Helper()
	key := Key{Task: task, Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Warm: &ws}); err != nil {
		t.Fatalf("up %s from the warm state: %v", task, err)
	}
	return d.name(task, string(Box))
}

func TestTwoBoxesFromOneWarmImageSeeItsFilesAndNotEachOthersWrites(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	ws := handWarmState(t, cfg.Prefix)
	one, two := upWarm(t, d, portal, "w1", ws), upWarm(t, d, portal, "w2", ws)
	for _, box := range []string{one, two} {
		if got := sh(t, "docker", "inspect", "-f", "{{.Config.Image}}", box); got != ws.Image {
			t.Errorf("%s runs %s, want the warm image", box, got)
		}
		if got := sh(t, "docker", "exec", box, "cat", "/home/rootless/warm-marker"); got != "warm" {
			t.Errorf("%s reads %q from the warm image's marker", box, got)
		}
		if mounts := sh(t, "docker", "inspect", "-f", "{{range .Mounts}}{{println .Destination}}{{end}}", box); strings.Contains(mounts, "/home/rootless/.cache") {
			t.Errorf("%s mounts a cache volume over the warm image's cache:\n%s", box, mounts)
		}
	}
	sh(t, "docker", "exec", one, "sh", "-c", "echo mine > /home/rootless/.cache/one && rm /home/rootless/warm-marker")
	if out, err := exec.Command("docker", "exec", two, "sh", "-c", "cat /home/rootless/warm-marker && test ! -e /home/rootless/.cache/one").CombinedOutput(); err != nil {
		t.Fatalf("the second Box sees the first one's writes: %v: %s", err, out)
	}
}
