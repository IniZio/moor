package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const innerDocker = "unix:///run/user/" + DefaultBoxUID + "/docker.sock"

// handWarmState commits a Box with a marker file, and keeps its inner Docker, holding one image, as the golden volume.
func handWarmState(t *testing.T, prefix string) domain.WarmState {
	t.Helper()
	name, ws := prefix+"-handwarm", domain.WarmState{Key: "hand", Image: prefix + "-warm:hand", Volume: prefix + "-warm-hand"}
	t.Cleanup(func() {
		_, _ = exec.Command("docker", "rm", "-f", name).CombinedOutput()
		_, _ = exec.Command("docker", "rmi", ws.Image).CombinedOutput()
		_, _ = exec.Command("docker", "volume", "rm", ws.Volume).CombinedOutput()
	})
	sh(t, "docker", "run", "-d", "--name", name, "--security-opt", "seccomp=unconfined", "--security-opt", "apparmor=unconfined",
		"--security-opt", "systempaths=unconfined", "--device", "/dev/net/tun", "-e", "DOCKER_TLS_CERTDIR=",
		"-v", ws.Volume+":/home/rootless/.local/share/docker", "--entrypoint", "dockerd-entrypoint.sh", testImages.Box, "dockerd", "--host="+innerDocker)
	for i := 0; exec.Command("docker", "exec", name, "docker", "-H", innerDocker, "version").Run() != nil; i++ {
		if i == 240 {
			t.Fatalf("the inner Docker of %s never answered: %s", name, sh(t, "docker", "logs", "--tail", "20", name))
		}
		time.Sleep(250 * time.Millisecond)
	}
	sh(t, "docker", "exec", name, "sh", "-c", "echo warm > /home/rootless/warm-marker && tar -cf - -C /etc hostname | docker -H "+innerDocker+" import - warmfixture:1")
	sh(t, "docker", "stop", name)
	sh(t, "docker", "commit", "--change", `ENTRYPOINT ["/usr/local/bin/box-entry.sh"]`, "--change", "CMD []", name, ws.Image)
	sh(t, "docker", "rm", "-v", name)
	return ws
}

// goldenSum is a checksum of every path and size in the golden volume, to tell whether anything changed it.
func goldenSum(t *testing.T, volume string) string {
	t.Helper()
	return sh(t, "docker", "run", "--rm", "--network", "none", "--user", "root", "-v", volume+":/g:ro", "--entrypoint", "sh", testImages.Box,
		"-c", "find /g -printf '%p %s\\n' | sort | md5sum")
}

func innerImages(box string) (string, error) {
	out, err := exec.Command("docker", "exec", box, "docker", "-H", innerDocker, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func upWarm(t *testing.T, d *Docker, portal string, task domain.TaskID, ws domain.WarmState) string {
	t.Helper()
	key := Key{Task: task, Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), key) })
	if err := d.Up(context.Background(), Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Warm: &ws}); err != nil {
		t.Fatalf("up %s from the warm state: %v", task, err)
	}
	return d.name(task, string(Box))
}

func TestTheBoxContentIsTheSameUnderAnotherTagAndDiffersForAnotherImage(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	retag := cfg.Prefix + "-retag:2"
	sh(t, "docker", "tag", testImages.Box, retag)
	t.Cleanup(func() { _, _ = exec.Command("docker", "rmi", retag).CombinedOutput() })
	ctx := context.Background()
	first, err := d.BoxContent(ctx, Images{})
	if err != nil || !strings.HasPrefix(first, "sha256:") {
		t.Fatalf("the content of the adapter's Box image: %q, %v", first, err)
	}
	if again, err := d.BoxContent(ctx, Images{Box: retag}); err != nil || again != first {
		t.Errorf("the same image under another tag has content %q, %v, want %q", again, err, first)
	}
	if desk, err := d.BoxContent(ctx, Images{Box: testImages.Desk}); err != nil || desk == first {
		t.Errorf("another image has content %q, %v, want one of its own", desk, err)
	}
}

func TestTwoBoxesFromOneWarmStateSeeItsFilesAndImagesAndNotEachOthersChanges(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	portal, _ := fakePortal(t)
	ws := handWarmState(t, cfg.Prefix)
	golden := goldenSum(t, ws.Volume)
	one, two := upWarm(t, d, portal, "w1", ws), upWarm(t, d, portal, "w2", ws)
	for _, box := range []string{one, two} {
		startedFrom(t, box, ws)
	}
	sh(t, "docker", "exec", one, "sh", "-c", "echo mine > /home/rootless/.cache/one && rm /home/rootless/warm-marker")
	sh(t, "docker", "exec", one, "docker", "-H", innerDocker, "rmi", "warmfixture:1")
	if out, err := exec.Command("docker", "exec", two, "sh", "-c", "cat /home/rootless/warm-marker && test ! -e /home/rootless/.cache/one").CombinedOutput(); err != nil {
		t.Fatalf("the second Box sees the first one's writes: %v: %s", err, out)
	}
	if got, err := innerImages(two); err != nil || got != "warmfixture:1" {
		t.Errorf("after the first Box removed the image, the second lists %q, %v", got, err)
	}
	if got := goldenSum(t, ws.Volume); got != golden {
		t.Errorf("the golden volume changed under the Boxes")
	}
}

// startedFrom checks the Box runs the warm image with no cache volume, and that its inner Docker has the golden
// volume's image in a copy of its own.
func startedFrom(t *testing.T, box string, ws domain.WarmState) {
	t.Helper()
	if got := sh(t, "docker", "inspect", "-f", "{{.Config.Image}}", box); got != ws.Image {
		t.Errorf("%s runs %s, want the warm image", box, got)
	}
	if got := sh(t, "docker", "exec", box, "cat", "/home/rootless/warm-marker"); got != "warm" {
		t.Errorf("%s reads %q from the warm image's marker", box, got)
	}
	mounts := sh(t, "docker", "inspect", "-f", "{{range .Mounts}}{{println .Name .Destination}}{{end}}", box)
	if strings.Contains(mounts, "/home/rootless/.cache") || strings.Contains(mounts, ws.Volume+" ") {
		t.Errorf("%s mounts a cache volume or the golden volume itself:\n%s", box, mounts)
	}
	if got, err := innerImages(box); err != nil || got != "warmfixture:1" {
		t.Errorf("the inner Docker of %s lists %q, %v, want the golden volume's image", box, got, err)
	}
}
