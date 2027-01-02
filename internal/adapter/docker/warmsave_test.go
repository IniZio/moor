package docker

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// prepareLine works a second time only where the saved .env and the saved volume are from the same run, as a database
// opens only with the password it was made with.
const prepareLine = `set -e
[ -f .env ] || sh setup.sh
docker image inspect base:1 >/dev/null 2>&1 || {
	mkdir /tmp/img && cp -L --parents /usr/bin/sh /usr/bin/cat $(ldd /usr/bin/sh /usr/bin/cat | grep -o '/[^ :]*\.so[^ :]*' | sort -u) /tmp/img
	ln -s usr/bin /tmp/img/bin
	tar -C /tmp/img --owner=0 --group=0 --numeric-owner -cf - . | docker import - base:1
}
docker run -i --rm --pull=never -v data:/data base:1 sh -c '[ -f /data/row ] || cat >/data/row' <.env
docker run --rm --pull=never -v data:/data base:1 cat /data/row | cmp - .env
echo set up`

const readData = "docker run --rm --pull=never -v data:/data base:1 cat /data/row"

type saveRig struct {
	keptRig
	box string
	key Key
}

func (r saveRig) save(key string) (domain.WarmState, error) {
	return r.d.SaveWarm(context.Background(), WarmSave{Key: key, Box: r.key, Dir: "shop", EtcHosts: []domain.EtcHost{{Name: "shop.test", Addr: domain.BoxAddr}}})
}

func (r saveRig) check(key, line string) (WarmChecked, error) {
	return r.d.CheckWarm(context.Background(), WarmBuild{Key: key, Task: r.key.Task, Checkout: r.src.at(r.src.main), Setup: line, Portal: r.portal, BoxToken: "box.t"})
}

func (r saveRig) prepare(clean bool) (SetupDone, error) {
	return r.d.RunSetup(context.Background(), SetupRun{Task: r.key.Task, Box: domain.MainBox, Dir: "shop", Line: prepareLine, Clean: clean}, nil)
}

func (r saveRig) answers(t *testing.T, when string) {
	t.Helper()
	out, err := inBox(r.d, r.key.Task, `cd /workspace/shop && `+readData+` | cmp - .env && echo "${HTTPS_PROXY%%:*} $MODE" && getent hosts shop.test | cut -d' ' -f1`)
	if err != nil || out != "http test\n127.0.0.1" {
		t.Errorf("%s the desk's command gave %q, %v", when, out, err)
	}
	ctx := context.Background()
	n, err := r.d.StartExec(ctx, r.key.Task, domain.MainBox, "shop", readData+" | cmp - .env", "")
	if err != nil {
		t.Fatalf("%s box_exec: %v", when, err)
	}
	var look ExecLook
	waitFor(t, "the exec to end", func() bool {
		look, err = r.d.LookExec(ctx, r.key.Task, domain.MainBox, n)
		return err != nil || look.State == domain.ExecEnded
	})
	if err != nil || look.Code != 0 {
		t.Errorf("%s box_exec ended %+v, %v", when, look, err)
	}
}

func savingBox(t *testing.T) saveRig {
	t.Helper()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	r := saveRig{keptRig: keptRig{d: d, src: keptRepo(t)}, key: Key{Task: "p1", Run: 1, Gen: 1}, box: d.name("p1", string(Box))}
	r.portal, _ = fakePortal(t, r.src.host)
	dropWarm(t, d, "kept")
	t.Cleanup(func() { _ = d.Down(context.Background(), r.key) })
	ctx := context.Background()
	if err := d.Up(ctx, Spec{Key: r.key, Portal: r.portal, BoxToken: "box.t", DeskToken: "desk.t", BoxEnv: []domain.EnvVar{{Name: "MODE", Value: "test"}}, Save: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Checkout(ctx, "p1", domain.MainBox, r.src.at(r.src.main)); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAPreparedBoxIsSavedAndCheckedAndGoesOn(t *testing.T) {
	t.Parallel()
	r := savingBox(t)
	refusesAChangedTree(t, r)
	if done, err := r.prepare(true); err != nil || done.Output == "" || done.PutBack != "" {
		t.Fatalf("set up: %+v, %v", done, err)
	}
	if again, err := r.prepare(true); err != nil || !strings.HasSuffix(again.Output, "set up") {
		t.Errorf("a start sent again after setup ended gave %+v, %v", again, err)
	}
	failedSaveLeavesTheBox(t, r)
	r.ws = savedOnce(t, r)
	keepsNoSecret(t, r.keptRig)
	if env := sh(t, "docker", "image", "inspect", "-f", "{{join .Config.Env \" \"}} ", r.ws.Image); !strings.Contains(env, "MODE= ") || !strings.Contains(env, "BOX_ENV= ") {
		t.Errorf("the image keeps the Box's own variables: %s", env)
	}
	checked, err := r.check("kept", prepareLine)
	if err != nil || checked.SetupFailed != "" || !strings.HasPrefix(checked.Output, "moor: put back from setup") || !strings.HasSuffix(checked.Output, "set up") {
		t.Fatalf("the check gave %+v, %v", checked, err)
	}
	r.answers(t, "after the check")
	laterTaskStartsFromIt(t, r)
	failedCheckRemovesTheState(t, r)
	r.answers(t, "after a failed check")
}

func refusesAChangedTree(t *testing.T, r saveRig) {
	t.Helper()
	desk := func(script string) {
		sh(t, "docker", "exec", r.d.name(r.key.Task, string(Desk)), "bash.real", "-c", "cd /workspace/shop && "+script)
	}
	for _, c := range []struct{ change, undo, want string }{
		{"echo mine > .env", "rm .env", "!! .env"},
		{"mkdir lib/cache && echo mine > lib/cache/x", "rm -r lib/cache", "!! lib/cache/"},
		{"echo mine > conf/tracked", "printf main > conf/tracked", "M conf/tracked"},
	} {
		desk(c.change)
		if _, err := r.prepare(true); err == nil || !strings.Contains(err.Error(), "could not be saved") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("setup after %q gave %v, want %q named", c.change, err, c.want)
		}
		desk(c.undo)
	}
	holds(t, r.box, map[string]string{"ls .env .git/moor-setup-out 2>/dev/null | wc -l": "0"})
}

func failedSaveLeavesTheBox(t *testing.T, r saveRig) {
	t.Helper()
	_, volume := r.d.warmNames("kept")
	holder := r.d.cfg.Prefix + "-holder"
	sh(t, "docker", "run", "-d", "--name", holder, "--network", "none", "--entrypoint", "sleep", "-v", volume+":/v", testImages.Box, "1000")
	if ws, err := r.save("kept"); err == nil {
		t.Errorf("a save over a volume in use gave %+v", ws)
	}
	sh(t, "docker", "rm", "-f", holder)
	r.answers(t, "after a failed save")
}

// savedOnce saves from what a save cut short left: a stopped Box, a volume with no image and the container copying into it.
func savedOnce(t *testing.T, r saveRig) domain.WarmState {
	t.Helper()
	image, volume := r.d.warmNames("kept")
	sh(t, "docker", "stop", "-t", "30", r.box)
	copying := append([]string{"run", "-d", "--name", r.d.name(r.key.Task, "kept")}, r.d.labels(r.key, "kept")...)
	sh(t, "docker", append(copying, "--network", "none", "--entrypoint", "sleep", "-v", volume+":/to", testImages.Box, "1000")...)
	assertPresent(t, false, object{"image", image})
	began := time.Now()
	ws, err := r.save("kept")
	if err != nil || ws.Image != image || ws.Volume != volume || ws.Commit != r.src.main {
		t.Fatalf("saved %+v, %v", ws, err)
	}
	t.Logf("saved in %s", time.Since(began).Round(100*time.Millisecond))
	r.answers(t, "after the save")
	up := sh(t, "docker", "inspect", "-f", "{{.State.StartedAt}}", r.box)
	again, err := r.save("kept")
	if err != nil || again != ws {
		t.Errorf("a repeat gave %+v, %v, want %+v", again, err, ws)
	}
	if now := sh(t, "docker", "inspect", "-f", "{{.State.StartedAt}}", r.box); now != up {
		t.Error("a repeat restarted the Box")
	}
	return ws
}

func laterTaskStartsFromIt(t *testing.T, r saveRig) {
	t.Helper()
	later := r.keptRig.box(t, "p2", r.src.main)
	if out := r.setup(t, "p2", "cat .env"); !strings.Contains(out, inTree(t, r.box, "cat .env")) {
		t.Errorf("the later task's .env: %s", out)
	}
	if got, want := inner(t, later, readData), inTree(t, r.box, "cat .env"); got != want {
		t.Errorf("the later task's volume holds %q, want %q", got, want)
	}
	holds(t, later, map[string]string{"cmp .env $HOME/.cache/built-env && echo same": "same"})
	if err := r.d.Down(context.Background(), Key{Task: "p2", Run: 1, Gen: 1}); err != nil {
		t.Fatal(err)
	}
}

func failedCheckRemovesTheState(t *testing.T, r saveRig) {
	t.Helper()
	checked, err := r.check("kept", "echo database exists; exit 3")
	if err != nil || !strings.Contains(checked.SetupFailed, "database exists") {
		t.Errorf("the check gave %+v, %v", checked, err)
	}
	assertPresent(t, false, object{"image", r.ws.Image}, object{"volume", r.ws.Volume})
	if left, _ := exec.Command("docker", "ps", "-aq", "--filter", "label="+labelProduct+"="+r.d.cfg.Prefix+"-wb").Output(); len(left) != 0 {
		t.Errorf("the check left containers %s", left)
	}
	if _, err := r.check("kept", "true"); err == nil || !strings.Contains(err.Error(), "not on this host") {
		t.Errorf("a check of a removed state gave %v", err)
	}
}
