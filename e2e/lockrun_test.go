//go:build realrun

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	lockHome = "example-org/team-home"
	lockSpec = "name: lock check\non:\n  workflow_dispatch:\nprompt: |\n" +
		"  Run `sleep 100`, then run `sleep 100` again, as two separate commands. Then run `git log -1 --format=%H` in the\n" +
		"  repository. Change no files, push nothing. Publish a result page whose line starts with pass and names that commit.\n"
	lockSkill = "---\nname: quick-check\ndescription: The quick check of this repository.\n---\nParse every shell script with bash -n.\n"
)

// lockRig starts the evidence rig on a home served by a test forge, whose first commit it gives, with the portal
// naming box as the Box image. Image cleanup is scoped to the runner's own images, so naming images here is safe.
func lockRig(t *testing.T, repo, box string) (*evidenceRig, *githometest.Server, string) {
	t.Helper()
	home := githometest.New(t, lockHome, githubtest.TokenFor("4242", []string{"team-home"}))
	first, err := home.Commit("main", map[string]string{"tasks/lock.yaml": lockSpec, "repos/github.com/" + repo + "/quick-check/SKILL.md": lockSkill})
	must(t, err)
	rig := startEvidenceRigWith(t, nil, []string{
		"PORTAL_HOME_REPO=github.com/" + lockHome, "PORTAL_HOME_GIT_BASE=" + home.URL(), "PORTAL_HOME_REFRESH=3s", runnerImages(box),
	})
	eventually(t, time.Minute, "the home fetched", func() bool { return strings.Contains(lockGet(t, rig.pt, "/api/task-specs"), "lock check") })
	return rig, home, first
}

func runnerImages(box string) string {
	return "PORTAL_RUNNER_ARGS=-box-image " + box + " -desk-image " + image("desk")
}

func lockRepo(t *testing.T) string {
	repo := os.Getenv("MOOR_EVIDENCE_REPO")
	if os.Getenv("MOOR_LOCK") != "1" || repo == "" {
		t.Skip("the lock run needs MOOR_LOCK=1 and the evidence run's settings")
	}
	return repo
}

// A task locks its home commit, images and runner build at its first start, and the runner fills in the commit it
// checked out, the Box image's id and the harness. A newer home commit and a runner of another build, started in place
// of the first while the task runs, change nothing in its lock; a task started after them locks the new ones, and
// scripts/lock-diff prints the two locks' difference. Both tasks then end on their own.
func TestALockedTaskKeepsItsHomeAndImagesAcrossARunnerRestart(t *testing.T) {
	repo := lockRepo(t)
	rig, home, first := lockRig(t, repo, image("box"))
	a := lockRun(t, rig, repo)
	lockA := lockOf(t, rig, a)
	t.Logf("task %s lock: %s", a, lockA)
	var filled domain.Lock
	must(t, json.Unmarshal([]byte(lockA), &filled))
	boxID := strings.TrimSpace(mustRun(t, "docker", "image", "inspect", "--format", "{{.Id}}", image("box")))
	if filled.Home != domain.Commit(first) || len(filled.Commit) != 40 || filled.BoxImage != boxID || !strings.HasPrefix(filled.Harness, "claude ") {
		t.Fatalf("task %s lock %s, want home %s, the commit checked out, Box image %s and the claude harness", a, lockA, first, boxID)
	}
	images := containerImages(t, rig.prefix, a)

	second, err := home.Commit("main", map[string]string{"tasks/lock.yaml": lockSpec, "tasks/later.yaml": strings.Replace(lockSpec, "lock check", "later check", 1)})
	must(t, err)
	eventually(t, time.Minute, "the newer home fetched", func() bool { return strings.Contains(lockGet(t, rig.pt, "/api/task-specs"), "later check") })
	swapRunner(t, rig, "lock-b", "claude")

	got, err := rig.db.Load(context.Background(), domain.TaskID(a))
	must(t, err)
	if got.State != domain.Running {
		t.Fatalf("task %s is %s after the restart, want running", a, got.State)
	}
	if again := lockOf(t, rig, a); again != lockA {
		t.Errorf("task %s lock changed across the restart:\n%s\n%s", a, lockA, again)
	}
	if now := containerImages(t, rig.prefix, a); now != images {
		t.Errorf("task %s containers changed images: %s, then %s", a, images, now)
	}
	t.Logf("task %s readopted, containers %s", a, images)

	b := lockRun(t, rig, repo)
	lockB := lockOf(t, rig, b)
	if !strings.Contains(lockB, second) || !strings.Contains(lockB, "lock-b") {
		t.Errorf("task %s lock names not the newer home %s and runner lock-b: %s", b, second, lockB)
	}
	cmd := exec.Command("sh", "../scripts/lock-diff", a, b)
	cmd.Env = append(os.Environ(), "PORTAL=http://"+rig.pt.addr, "AUTH="+userHeader+": Mia")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lock-diff: %v: %s", err, out)
	}
	t.Log("\n" + string(out))
	if rig.out != "" {
		must(t, os.WriteFile(filepath.Join(rig.out, "lock-diff.md"), out, 0o600))
	}
	for _, id := range []string{a, b} {
		end, stopped := endOrStop(t, rig.pt, rig.db, domain.TaskID(id), 8*time.Minute)
		t.Logf("task %s ended %s, stopped by the test: %v %s", id, end.State, stopped, end.Failure)
	}
}

// The runner's image cleanup keeps a Box image only a live task's lock names. The task runs the standin harness, which
// makes no Box, so no container uses its Box image. The portal then names one Box image and another: the runner removes
// the one no lock names, which shows the cleanup ran, and keeps the locked one.
func TestTheImageCleanupKeepsAnImageOnlyALiveTasksLockNames(t *testing.T) {
	repo := lockRepo(t)
	locked, later := distinctImage(t, "box", "locked"), distinctImage(t, "box", "later")
	rig, _, _ := lockRig(t, repo, locked)
	swapRunner(t, rig, "lock-standin", "standin")
	a := lockRun(t, rig, repo)
	if l := lockOf(t, rig, a); !strings.Contains(l, locked) {
		t.Fatalf("task %s lock names not %s: %s", a, locked, l)
	}
	restartPortal(t, rig, later)
	restartPortal(t, rig, image("box"))
	eventually(t, 2*time.Minute, "the runner removed "+later, func() bool {
		b, err := os.ReadFile(rig.runner.log)
		must(t, err)
		return strings.Contains(string(b), "removed an old task image") && strings.Contains(string(b), later)
	})
	if out, err := exec.Command("docker", "image", "inspect", "--format", "{{.Id}}", locked).CombinedOutput(); err != nil {
		t.Fatalf("the locked image %s was removed: %s", locked, out)
	}
	if boxes := strings.TrimSpace(mustRun(t, "docker", "ps", "-a", "--filter", "ancestor="+locked, "--format", "{{.Names}}")); boxes != "" {
		t.Fatalf("containers %s use %s, so the lock was not the only thing keeping it", boxes, locked)
	}
	t.Logf("task %s keeps %s; %s was removed", a, locked, later)
	endOrStop(t, rig.pt, rig.db, domain.TaskID(a), 0)
}

// distinctImage builds an image of the part with its own id under a tag only this test uses, removed at the end.
func distinctImage(t *testing.T, part, label string) string {
	t.Helper()
	tag := image(part) + "-" + label
	cmd := exec.Command("docker", "build", "-q", "-t", tag, "-")
	cmd.Stdin = strings.NewReader("FROM " + image(part) + "\nLABEL moor.test=" + label + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", tag, err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", tag).Run() })
	return tag
}

// swapRunner stops the rig's runner and starts one of another build with the harness given, and waits for it to link.
func swapRunner(t *testing.T, rig *evidenceRig, build, harness string) {
	t.Helper()
	rig.runner.stop(t)
	bin := filepath.Join(rig.dir, "runner-"+build)
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version="+build, "-o", bin, "../cmd/runner").CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", build, err, out)
	}
	args := slices.Clone(rig.runnerArgs)
	args[slices.Index(args, "-harness")+1] = harness
	rig.runner = start(t, build, nil, bin, args...)
	eventually(t, time.Minute, build+" linked", func() bool { return machineBuild(t, rig.pt, rig.machine) == build })
}

// restartPortal starts the portal again naming box as the Box image, and waits for the runner to answer its offer of
// the images, which it records as the machine's Box image.
func restartPortal(t *testing.T, rig *evidenceRig, box string) {
	t.Helper()
	rig.pt.p.stop(t)
	rig.pt.env = append(slices.DeleteFunc(rig.pt.env, func(e string) bool { return strings.HasPrefix(e, "PORTAL_RUNNER_ARGS=") }), runnerImages(box))
	rig.pt.start(t)
	eventually(t, time.Minute, "the runner took the offer of "+box, func() bool {
		m, err := rig.db.Machine(context.Background(), domain.RunnerID(rig.machine))
		must(t, err)
		return m.BoxImage == box
	})
}

// lockRun runs the lock spec on the repository and waits for the task to run.
func lockRun(t *testing.T, rig *evidenceRig, repo string) string {
	t.Helper()
	var out struct {
		Task struct{ ID string } `json:"task"`
	}
	rig.pt.call(t, "POST", "/api/task-specs/lock%20check/run", map[string]any{"input": repo}, &out)
	eventually(t, 10*time.Minute, "task "+out.Task.ID+" running", func() bool {
		got, err := rig.db.Load(context.Background(), domain.TaskID(out.Task.ID))
		must(t, err)
		if got.State == domain.Failed {
			t.Fatalf("task %s failed: %s", got.ID, got.Failure)
		}
		return got.State == domain.Running && got.Lock != nil && got.Lock.BoxImage != ""
	})
	return out.Task.ID
}

func lockOf(t *testing.T, rig *evidenceRig, id string) string {
	t.Helper()
	var snap struct {
		Task struct {
			Lock json.RawMessage `json:"lock"`
		} `json:"task"`
	}
	must(t, json.Unmarshal([]byte(lockGet(t, rig.pt, "/api/tasks/"+id)), &snap))
	if len(snap.Task.Lock) == 0 {
		t.Fatalf("task %s has no lock", id)
	}
	return string(snap.Task.Lock)
}

func lockGet(t *testing.T, pt *portal, path string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://"+pt.addr+path, nil)
	must(t, err)
	req.Header.Set(userHeader, "Mia")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	must(t, err)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
	}
	return string(b)
}

// containerImages names each of the task's containers with the image id it runs.
func containerImages(t *testing.T, prefix, id string) string {
	t.Helper()
	return strings.TrimSpace(mustRun(t, "sh", "-c", "docker ps --filter name=^"+prefix+"-"+id+"- --format '{{.Names}}' | sort | xargs -r docker inspect --format '{{.Name}} {{.Image}}'"))
}

func machineBuild(t *testing.T, pt *portal, id string) string {
	var rows struct {
		Machines []struct{ ID, Build string } `json:"machines"`
	}
	pt.call(t, "GET", "/api/machines", nil, &rows)
	for _, r := range rows.Machines {
		if r.ID == id {
			return r.Build
		}
	}
	return ""
}
