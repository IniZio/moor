package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const sharedSetup = `set -e
mkdir /tmp/img && cd /tmp/img
cp -L --parents /usr/bin/sh /usr/bin/cat /usr/bin/sleep /usr/bin/ls $(ldd /usr/bin/sh /usr/bin/cat /usr/bin/sleep /usr/bin/ls | grep -o '/[^ :]*\.so[^ :]*' | sort -u) .
echo first > word
[ -e bin ] || ln -s usr/bin bin
tar --owner=0 --group=0 --numeric-owner -cf - . | docker import - base:1
mkdir /tmp/ctx && cd /tmp/ctx
printf 'FROM base:1\nCOPY word /word\nRUN ["/usr/bin/sh", "-c", "echo made > /made"]\n' > Dockerfile
echo layer > word
docker build -q -t app:1 .
docker run --rm --pull=never -v data:/data app:1 sh -c 'echo saved > /data/row'
docker run --pull=never --name ended app:1 sh -c 'echo kept > /own'
docker run --pull=never -d --name live --restart always -v data:/data app:1 sleep 100000
`

func builtShared(t *testing.T, d *Docker) (domain.WarmState, string) {
	t.Helper()
	url, host, head, _ := gitSource(t)
	portal, _ := fakePortal(t, host)
	dropWarm(t, d, "shared")
	b := WarmBuild{Key: "shared", Task: "wsb", Checkout: Checkout{URL: url, Host: host, Commit: head}, Setup: sharedSetup, Portal: portal, BoxToken: "box.t"}
	ws, err := d.BuildWarm(context.Background(), b)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return ws, portal
}

func inner(t *testing.T, box, script string) string {
	t.Helper()
	return sh(t, "docker", "exec", "-e", "DOCKER_HOST="+innerDocker, box, "sh", "-c", script)
}

const readRow = "docker run --rm --pull=never -v data:/data app:1 cat /word /made /data/row"

func keepsSaved(t *testing.T, box, row string) {
	t.Helper()
	if got := inner(t, box, readRow); got != "layer\nmade\n"+row {
		t.Errorf("%s reads %q from the saved image and volume, want its layers and the row %q", box, got, row)
	}
	if got := inner(t, box, "docker start ended >/dev/null && docker wait ended && docker cp ended:/own - | tar -xO"); got != "0\nkept" {
		t.Errorf("the container that had ended gave %q when started again in %s", got, box)
	}
	if got := inner(t, box, "docker exec live sh -c 'echo x > /mine && cat /mine'"); got != "x" {
		t.Errorf("the container that ran when the state was saved writes %q in %s", got, box)
	}
}

func TestBoxesOfOneWarmStateShareItsLayersAndKeepTheirOwnDataThroughSleepAndANewBox(t *testing.T) {
	t.Parallel()
	cfg := adapter(t)
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ws, portal := builtShared(t, d)
	golden := goldenSum(t, ws.Volume)
	one, two := upWarm(t, d, portal, "s1", ws), upWarm(t, d, portal, "s2", ws)
	for _, box := range []string{one, two} {
		keepsSaved(t, box, "saved")
		linkedNotCopied(t, box, ws)
	}
	inner(t, one, "docker run --rm --pull=never -v data:/data app:1 sh -c 'echo mine > /data/row' && docker rmi -f base:1 && docker tag app:1 own:1")
	keepsSaved(t, two, "saved")
	if got := inner(t, two, "docker image ls -q own; docker image ls -q base | wc -l"); got != "1" {
		t.Errorf("the second Box sees the first one's images: %q", got)
	}

	ctx, key := context.Background(), Key{Task: "s1", Run: 1, Gen: 1}
	if err := d.StopBox(ctx, key, domain.MainBox); err != nil {
		t.Fatal(err)
	}
	staysBusy(t, cfg, ws)
	if _, err := d.StartBox(ctx, key, domain.MainBox, nil, nil); err != nil {
		t.Fatalf("wake: %v", err)
	}
	keepsSaved(t, one, "mine")
	t.Run("a Box made again keeps its data, given another warm state", func(t *testing.T) { madeAgain(t, d, portal, ws) })
	t.Run("a fill cut short starts over", func(t *testing.T) { fillsAgain(t, d, portal, ws) })
	if got := goldenSum(t, ws.Volume); got != golden {
		t.Errorf("the golden volume changed under the Boxes")
	}
	removedAfterTheBoxes(t, cfg, ws)
}

func linkedNotCopied(t *testing.T, box string, ws domain.WarmState) {
	t.Helper()
	mounts := sh(t, "docker", "inspect", "-f", "{{range .Mounts}}{{println .Name .Destination .RW}}{{end}}", box)
	if !strings.Contains(mounts, ws.Volume+" /golden false") {
		t.Errorf("%s does not mount the golden volume read-only:\n%s", box, mounts)
	}
	if n := inner(t, box, "find /home/rootless/.local/share/docker/containerd/daemon -type l | wc -l"); n == "0" {
		t.Errorf("%s holds a whole copy of the golden volume", box)
	}
	if out, err := exec.Command("docker", "exec", "-u", "0", box, "touch", "/golden/x").CombinedOutput(); err == nil {
		t.Errorf("%s wrote into the golden volume: %s", box, out)
	}
}

func staysBusy(t *testing.T, cfg Config, ws domain.WarmState) {
	t.Helper()
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.RemoveWarm(context.Background(), []string{ws.Key})
	if err != nil || !slices.Equal(got.Busy, []string{ws.Key}) || len(got.Gone) != 0 {
		t.Errorf("removed %+v, %v, want the state busy", got, err)
	}
	assertPresent(t, true, object{"image", ws.Image}, object{"volume", ws.Volume})
}

func madeAgain(t *testing.T, d *Docker, portal string, ws domain.WarmState) {
	other := ws
	_, other.Volume = plantWarm(t, d, d.cfg.Prefix, "other", false, true)
	box := d.name("s1", string(Box))
	sh(t, "docker", "rm", "-f", box)
	spec := Spec{Key: Key{Task: "s1", Run: 1, Gen: 1}, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Warm: &other}
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatalf("make the Box again: %v", err)
	}
	keepsSaved(t, box, "mine")
}

func fillsAgain(t *testing.T, d *Docker, portal string, ws domain.WarmState) {
	box, data := d.name("s2", string(Box)), d.name("s2", volBoxDocker)
	sh(t, "docker", "rm", "-f", box)
	sh(t, "docker", "run", "--rm", "--network", "none", "--user", "root", "-v", data+":/v", "--entrypoint", "sh", testImages.Box,
		"-c", "rm /v/.moor-golden && rm -rf /v/volumes /v/containerd/daemon/io.containerd.metadata.v1.bolt && echo half > /v/engine-id")
	spec := Spec{Key: Key{Task: "s2", Run: 1, Gen: 1}, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t", Warm: &ws}
	if err := d.Up(context.Background(), spec); err != nil {
		t.Fatalf("fill the volume again: %v", err)
	}
	keepsSaved(t, box, "saved")
}

func removedAfterTheBoxes(t *testing.T, cfg Config, ws domain.WarmState) {
	t.Helper()
	d, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range []domain.TaskID{"s1", "s2"} {
		sh(t, "docker", "rm", "-f", d.name(task, string(Box)))
	}
	staysBusy(t, cfg, ws)
	for _, task := range []domain.TaskID{"s1", "s2"} {
		if err := d.Down(context.Background(), Key{Task: task, Run: 1, Gen: 1}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.RemoveWarm(context.Background(), []string{ws.Key})
	if err != nil || !slices.Equal(goneKeys(got), []string{ws.Key}) {
		t.Fatalf("after the Boxes went: %+v, %v", got, err)
	}
	assertPresent(t, false, object{"image", ws.Image}, object{"volume", ws.Volume})
}
