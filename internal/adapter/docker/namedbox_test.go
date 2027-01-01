package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestNamedBoxAddressesKeepMainAtTenAndGiveOthersAFreeOneUpToTheLimit(t *testing.T) {
	api, _ := domain.ParseBoxName("api")
	for _, c := range []struct {
		name  domain.BoxName
		own   string
		taken []string
		want  byte
	}{
		{domain.MainBox, "", []string{"10.213.0.11"}, 10},
		{api, "", nil, 11},
		{api, "", []string{"10.213.0.10", "10.213.0.11"}, 12},
		{api, "10.213.0.13", []string{"10.213.0.11"}, 13},
		{api, "10.213.0.11", []string{"10.213.0.11"}, 12},
	} {
		if got, err := boxHost(c.name, c.own, c.taken); err != nil || got != c.want {
			t.Errorf("boxHost(%s, %q, %v) = %d, %v, want %d", c.name, c.own, c.taken, got, err, c.want)
		}
	}
	full := []string{"10.213.0.10", "10.213.0.11", "10.213.0.12", "10.213.0.13"}
	if _, err := boxHost(api, "", full); !errors.Is(err, ErrTooManyBoxes) || !strings.Contains(err.Error(), "4 Boxes") {
		t.Fatalf("a fifth Box: %v, want ErrTooManyBoxes naming 4 Boxes", err)
	}
}

// TestNamedBoxesReachEachOtherByNameShareTheWorkTreeAndStopAlone brings up the main Box and a fresh Box named api
// whose warm state does not exist, so only Fresh lets it start.
func TestNamedBoxesReachEachOtherByNameShareTheWorkTreeAndStopAlone(t *testing.T) {
	t.Parallel()
	d, err := New(adapter(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	key := Key{Task: "nb", Run: 1, Gen: 1}
	t.Cleanup(func() { _ = d.Down(context.Background(), Key{Task: key.Task, Run: 99, Gen: 99}) })
	portal, _ := fakePortal(t)
	spec := Spec{Key: key, Portal: portal, BoxToken: "box.t", DeskToken: "desk.t"}
	if err := d.Up(ctx, spec); err != nil {
		t.Fatal(err)
	}
	api, _ := domain.ParseBoxName("api")
	named := spec
	named.BoxName, named.Fresh = api, true
	named.Warm = &domain.WarmState{Key: "nb1-missing", Image: "nb1-missing:warm", Volume: "nb1-missing"}
	if err := d.Up(ctx, named); err != nil {
		t.Fatalf("up api: %v", err)
	}
	apiBox := d.name(key.Task, "box-api")
	labels := sh(t, "docker", "inspect", "-f", `{{index .Config.Labels "moor.part"}} {{index .Config.Labels "moor.box"}}`, apiBox)
	if labels != "box-api api" {
		t.Fatalf("api's labels are %q", labels)
	}
	for _, v := range []string{"boxdocker-api", "boxcache-api"} {
		sh(t, "docker", "volume", "inspect", d.name(key.Task, v))
	}
	onDesk(t, d, key.Task, "mkdir /skills/audit && printf '#!/bin/sh\\necho outdated\\n' > /skills/audit/list.sh && chmod 555 /skills/audit/list.sh")
	boxesReadSkills(t, d, key.Task, "box", "box-api")
	inApi(t, d, apiBox, `mkdir -p /tmp/api && printf 'api says hi' > /tmp/api/index.html && cd /tmp/api && `+
		`setsid -f python3 -m http.server 3000 >/dev/null 2>&1 && `+
		`for i in $(seq 100); do curl -sf --noproxy '*' localhost:3000/ >/dev/null && exit; sleep 0.1; done; exit 1`)
	reachedByName(t, d, key.Task)
	setupOncePerTree(t, d, key.Task, api)

	if err := d.StopBox(ctx, key, api); err != nil {
		t.Fatalf("stop api: %v", err)
	}
	if state := sh(t, "docker", "inspect", "-f", "{{.State.Running}}", d.name(key.Task, string(Box))); state != "true" {
		t.Fatalf("stopping api left main running %s", state)
	}
	if started, err := d.StartBox(ctx, key, api, nil, nil); err != nil || started != domain.BoxStartedFromStop {
		t.Fatalf("start api again: %v, %v", started, err)
	}
	if addr := sh(t, "docker", "exec", apiBox, "getent", "hosts", "api"); !strings.Contains(addr, ".11 ") {
		t.Fatalf("api after its restart is at %q, want .11", addr)
	}
	boxesReadSkills(t, d, key.Task, "box", "box-api")
}

// boxesReadSkills checks each Box runs the skill script the desk placed in /skills, with its mode, and cannot
// change it, so the desk's copy stays what the harness loads.
func boxesReadSkills(t *testing.T, d *Docker, task domain.TaskID, boxes ...string) {
	t.Helper()
	for _, b := range boxes {
		box := d.name(task, b)
		if got := sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", "stat -c %a /skills/audit/list.sh && /skills/audit/list.sh"); got != "555\noutdated" {
			t.Errorf("%s runs /skills/audit/list.sh as %q, want its mode 555 and the script's output", b, got)
		}
		if out, err := exec.Command("docker", "exec", "-u", "0", box, "sh", "-c", "touch /skills/audit/new").CombinedOutput(); err == nil {
			t.Errorf("%s wrote into /skills: %s", b, out)
		}
	}
}

func inApi(t *testing.T, d *Docker, box, script string) {
	t.Helper()
	sh(t, "docker", "exec", "-u", DefaultBoxUID, box, "sh", "-c", script)
}

// reachedByName checks main reaches api by name from its shell and from a nested container, whose names the relay
// answers, and api reaches main by name.
func reachedByName(t *testing.T, d *Docker, task domain.TaskID) {
	t.Helper()
	if out, err := inBox(d, task, "curl -sS --noproxy '*' http://api:3000/"); err != nil || out != "api says hi" {
		t.Fatalf("main's shell to http://api:3000: %v: %s", err, out)
	}
	out, err := inBox(d, task, "docker run --rm "+nestedImage+" -sS -m 10 http://api:3000/")
	if err != nil || !strings.HasSuffix(out, "api says hi") {
		t.Fatalf("a nested container in main to http://api:3000: %v: %s", err, out)
	}
	if addr := sh(t, "docker", "exec", d.name(task, "box-api"), "getent", "hosts", "main"); !strings.Contains(addr, ".10 ") {
		t.Fatalf("api finds main at %q, want .10", addr)
	}
}

// setupOncePerTree starts the same setup line in main and api at once: the work tree they share runs it once.
func setupOncePerTree(t *testing.T, d *Docker, task domain.TaskID, other domain.BoxName) {
	t.Helper()
	inApi(t, d, d.name(task, "box-api"), "mkdir -p /workspace/.git")
	line := "echo ran >> /workspace/setup-runs; sleep 2"
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, n := range []domain.BoxName{domain.MainBox, other} {
		wg.Go(func() { _, errs[i] = d.Setup(context.Background(), task, n, line) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("setup in both Boxes: %v", err)
	}
	if runs := sh(t, "docker", "exec", d.name(task, "box-api"), "cat", "/workspace/setup-runs"); runs != "ran" {
		t.Fatalf("the shared work tree ran setup %q", runs)
	}
}
