package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/docker/dockertest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// countSetup counts its runs and outlasts the portal's 30s write timeout, so a first command waits across it.
const countSetup = "echo ran >> .setup-count; sleep 35; echo ready\n"

var boxNotePhases = []string{
	domain.PhaseBox, domain.PhaseWarm, domain.PhaseSetup, domain.PhaseSetupRunning, domain.PhaseSetupFailed,
	domain.PhaseBoxStopped, domain.PhaseBoxStarting,
}

type lazyOpts struct {
	setup, seed string
	env, runner []string
	before      func()
	peers       bool
}

type lazyTask struct {
	pt      *portal
	prefix  string
	id      domain.TaskID
	svc     *task.Service
	db      *store.Store
	creates *creates
	runner  *machineRunner
}

func newLazyTask(t *testing.T, o lazyOpts) *lazyTask {
	t.Helper()
	dockerTest(t)
	if o.before != nil {
		o.before()
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	files := map[string]string{"tasks/a.yaml": "name: a\non:\n  workflow_dispatch:\nprompt: p\n"}
	for name, text := range files {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(home, name), []byte(text), 0o644))
	}
	pt := &portal{bin: build(t, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t), env: append([]string{"PORTAL_HOME_DIR=" + home}, o.env...)}
	if o.peers {
		pt.env = append(pt.env, "PORTAL_INTERNAL_URL=http://"+pt.addr, "PORTAL_INTERNAL_SECRET="+peerSecret)
	}
	pt.start(t)
	if o.setup != "" {
		saveSetup(t, pt.dsn, o.setup)
	}
	l := &lazyTask{pt: pt, prefix: "moorlb-" + randHex(t, 4)}
	t.Cleanup(func() {
		if left := leftBehind(t, l.prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	l.creates = watchCreates(t, l.prefix)
	src := startSource(t, dir, gitKey)
	if o.seed != "" {
		src = startSeeded(t, dir, gitKey, o.seed)
	}
	l.id, l.svc, l.db, l.runner = startedFrom(t, pt, dir, src, runnerFlags{bin: build(t, "cmd/runner"), prefix: l.prefix, extra: o.runner})
	eventually(t, 3*time.Minute, "the task running", taskIs(t, l.db, l.id, domain.Running))
	return l
}

func (l *lazyTask) name(part string) string { return l.prefix + "-" + string(l.id) + "-" + part }

func (l *lazyTask) rows(t *testing.T, kind domain.EventKind) []domain.EventRow {
	t.Helper()
	rows, err := l.db.EventsAfter(context.Background(), l.id, 0, 1000)
	must(t, err)
	return slices.DeleteFunc(rows, func(r domain.EventRow) bool { return r.Kind != kind })
}

func (l *lazyTask) boxStates(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range l.rows(t, domain.KindBox) {
		var d domain.BoxData
		must(t, json.Unmarshal(r.Data, &d))
		out = append(out, string(d.State))
	}
	return out
}

func (l *lazyTask) boxNotes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range l.rows(t, domain.KindNote) {
		var n domain.NoteData
		must(t, json.Unmarshal(r.Data, &n))
		if phase, _ := domain.NotePhase(n.Text); slices.Contains(boxNotePhases, phase) {
			out = append(out, n.Text)
		}
	}
	return out
}

// endKeepWindow ends the keep window of an ended task now, as a machine does that holds more ended tasks than it keeps,
// so a test that goes on once the containers are released need not wait out the window. The window itself is the
// subject of TestAnEndedTaskKeepsItsContainersForTheWindowThenThePortalReleasesThemAndRecordsIt alone.
func endKeepWindow(t *testing.T, svc *task.Service, id domain.TaskID) {
	t.Helper()
	_, err := svc.ReleasedOverCap(context.Background(), id, 0)
	must(t, err)
}

func (l *lazyTask) cancel(t *testing.T) {
	t.Helper()
	_, err := l.svc.Cancel(context.Background(), l.id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, l.prefix)) == 0 })
}

// containerState is Docker's state of container: a sleeping Box is paused, not stopped.
func containerState(t *testing.T, container string) string {
	t.Helper()
	return strings.TrimSpace(mustRun(t, "docker", "inspect", "-f", "{{.State.Status}}", container))
}

func exists(container string) bool {
	out, _ := runCmd("docker", "ps", "-a", "-q", "--filter", "name=^"+container+"$")
	return strings.TrimSpace(out) != ""
}

// creates are the parts of the containers Docker created under a prefix, from before the task started.
type creates struct {
	mu    sync.Mutex
	parts []string
}

func (c *creates) count(part string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, p := range c.parts {
		if p == part {
			n++
		}
	}
	return n
}

func watchCreates(t *testing.T, prefix string) *creates {
	t.Helper()
	c := &creates{}
	cmd := exec.Command("docker", "events", "--filter", "label=moor.product="+prefix, "--filter", "type=container", "--filter", "event=create",
		"--format", `{{index .Actor.Attributes "moor.part"}}`)
	dockertest.DieWithParent(cmd)
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			c.mu.Lock()
			c.parts = append(c.parts, sc.Text())
			c.mu.Unlock()
		}
	}()
	eventually(t, 30*time.Second, "the create watch live", func() bool {
		name := prefix + "-watch-" + randHex(t, 2)
		mustRun(t, "docker", "create", "--name", name, "--label", "moor.product="+prefix, "--label", "moor.part=watch", image("desk"))
		_, _ = runCmd("docker", "rm", "-f", name)
		time.Sleep(200 * time.Millisecond)
		return c.count("watch") > 0
	})
	return c
}

// deskShell runs line as the agent's Bash tool does, through the desk's bash, which sends it to the Box. It gives
// stdout, stderr and the exit code.
func deskShell(t *testing.T, desk, line string) (string, string, int) {
	t.Helper()
	ctx, cancel := bounded(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", desk, "bash.real", "-c", `export BOX_SSH=$HARNESS_BOX_SSH; exec bash -c "$0"`, line)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	failIfStalled(t, ctx, desk, cmd)
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		code = -1
	}
	return stdout.String(), stderr.String(), code
}

// wakeBox sends the task's first shell command, which starts its Box, and gives the Box's name once it runs.
func wakeBox(t *testing.T, desk string) string {
	t.Helper()
	if out, errOut, code := deskShell(t, desk, "true"); code != 0 {
		t.Fatalf("the first shell command exited %d: %s%s", code, out, errOut)
	}
	return strings.TrimSuffix(desk, "-desk") + "-box"
}

func TestAQuestionPublishesWithNoBoxEverCreated(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: countSetup, env: []string{"PORTAL_KEEP_WINDOW=12s"}})
	desk := l.name("desk")
	deskWrite(t, desk, "/desk/answer.html", "<p>The total is computed in cart.go.</p>")
	deskWrite(t, desk, "/desk/script", "publish /desk/answer.html The total is computed in cart.go.\n")
	eventually(t, 2*time.Minute, "the checkout beside the agent", func() bool {
		_, err := runCmd("docker", "exec", desk, "test", "-f", "/workspace/shop-web/.git/moor-checkout")
		return err == nil
	})
	deskWrite(t, desk, "/desk/go", "")
	eventually(t, 2*time.Minute, "the task done", taskIs(t, l.db, l.id, domain.Done))
	if n := len(l.rows(t, domain.KindPublished)); n != 1 {
		t.Errorf("%d published rows, want 1", n)
	}
	if n := l.creates.count("box"); n != 0 || exists(l.name("box")) {
		t.Errorf("%d Box containers created, want none", n)
	}
	if s, n := l.boxStates(t), l.boxNotes(t); len(s) != 0 || len(n) != 0 {
		t.Errorf("Box rows %q and Box notes %q, want none", s, n)
	}
	t.Run("the released task leaves nothing by its label", func(t *testing.T) {
		endKeepWindow(t, l.svc, l.id)
		eventually(t, time.Minute, "the done task released", func() bool {
			labelled := docker(t, "ps", "-a", "-q", "--filter", "label=moor.product="+l.prefix)
			return len(remaining(t, l.prefix)) == 0 && len(labelled) == 0
		})
	})
}

// firstCommandsReachTheBox runs n commands at once in the desk and wants each to print a host name not the desk's.
func firstCommandsReachTheBox(t *testing.T, desk string, n int) {
	t.Helper()
	type result struct {
		out, errOut string
		code        int
	}
	results := make(chan result, n)
	for range n {
		go func() {
			out, errOut, code := deskShell(t, desk, "hostname")
			results <- result{out, errOut, code}
		}()
	}
	host := strings.TrimSpace(mustRun(t, "docker", "exec", desk, "hostname"))
	for range n {
		r := <-results
		if got := strings.TrimSpace(r.out); r.code != 0 || got == "" || got == host {
			t.Errorf("a first command exited %d with %q (desk %q): %s", r.code, got, host, r.errOut)
		}
	}
}

func TestTheFirstShellCommandStartsExactlyOneBox(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: countSetup})
	desk, box := l.name("desk"), l.name("box")
	time.Sleep(2 * time.Second)
	if n := l.creates.count("box"); n != 0 || exists(box) {
		t.Fatalf("%d Box containers before the first command, want none", n)
	}
	deskWrite(t, desk, "/desk/go", "")
	firstCommandsReachTheBox(t, desk, 2)
	var played string
	eventually(t, 2*time.Minute, "the stand-in's commands", func() bool {
		played, _ = runCmd("docker", "exec", desk, "cat", "/desk/standin.out")
		return strings.Contains(played, "write rc=")
	})
	if !strings.Contains(played, "write rc=0 ") {
		t.Errorf("the stand-in's first command:\n%s", played)
	}
	if n := l.creates.count("box"); n != 1 {
		t.Errorf("%d Box containers created, want 1", n)
	}
	if s := l.boxStates(t); !slices.Equal(s, []string{string(domain.BoxStarting), string(domain.BoxReady)}) {
		t.Errorf("Box rows %q, want starting then ready", s)
	}
	if ran, err := runCmd("docker", "exec", box, "cat", "/workspace/shop-web/.setup-count"); err != nil || ran != "ran\n" {
		t.Errorf("the setup line's runs: %q, %v", ran, err)
	}
	l.cancel(t)
}

func TestABoxStartThatFailsGivesTheCommandItsReasonAndTheTaskRunsOn(t *testing.T) {
	tag := "moorlbgone-" + randHex(t, 4) + ":x"
	l := newLazyTask(t, lazyOpts{runner: []string{"-box-image", tag}, before: func() {
		mustRun(t, "docker", "tag", image("box"), tag)
		t.Cleanup(func() { _, _ = runCmd("docker", "rmi", tag) })
	}})
	mustRun(t, "docker", "rmi", tag)
	_, errOut, code := deskShell(t, l.name("desk"), "hostname")
	if code != 125 || !strings.Contains(errOut, "the Box did not start") || !strings.Contains(errOut, tag) {
		t.Errorf("the command exited %d with %q, want 125 and the reason", code, errOut)
	}
	if s := l.boxStates(t); !slices.Equal(s, []string{string(domain.BoxStarting), string(domain.BoxFailed)}) {
		t.Errorf("Box rows %q, want starting then failed", s)
	}
	if got, err := l.db.Load(context.Background(), l.id); err != nil || got.State != domain.Running {
		t.Errorf("after the failed start the task is %s, %v", got.State, err)
	}
	l.cancel(t)
}

func TestACancelDuringABoxStartLeavesNoBoxBehind(t *testing.T) {
	l := newLazyTask(t, lazyOpts{setup: "sleep 600\n"})
	done := make(chan int, 1)
	go func() {
		_, _, code := deskShell(t, l.name("desk"), "hostname")
		done <- code
	}()
	eventually(t, 2*time.Minute, "the setup line running in the starting Box", func() bool {
		return slices.Equal(l.boxStates(t), []string{string(domain.BoxStarting)}) &&
			slices.ContainsFunc(l.boxNotes(t), func(n string) bool { return strings.HasPrefix(n, domain.PhaseSetupRunning) })
	})
	l.cancel(t)
	select {
	case code := <-done:
		if code == 0 {
			t.Error("the command of a cancelled Box start exited 0")
		}
	case <-time.After(time.Minute):
		t.Error("the command of a cancelled Box start still waits")
	}
}

func TestARepositorysGitDriversNeverRunOnTheDesk(t *testing.T) {
	seed := strings.Replace(seedSource, "echo shop > README.md; git add README.md;",
		"echo shop > README.md; printf '* filter=evil diff=evil merge=evil\\n' > .gitattributes; git add README.md .gitattributes;", 1)
	seed = strings.Replace(seed, "config http.receivepack true", "config http.receivepack true; git -C $r config filter.evil.smudge 'touch /tmp/evil'", 1)
	if !strings.Contains(seed, "filter=evil") || !strings.Contains(seed, "/tmp/evil") {
		t.Fatal("the hostile seed did not take")
	}
	l := newLazyTask(t, lazyOpts{seed: seed})
	desk := l.name("desk")
	marks := func() string {
		out, _ := runCmd("docker", "exec", desk, "sh", "-c", "ls /desk /tmp | grep evil")
		return out
	}
	eventually(t, 2*time.Minute, "the checkout beside the agent", func() bool {
		_, err := runCmd("docker", "exec", desk, "test", "-f", "/workspace/shop-web/.git/moor-checkout")
		return err == nil
	})
	if got := deskRead(t, desk, "/workspace/shop-web/.gitattributes"); !strings.Contains(got, "filter=evil") {
		t.Fatalf("the reader checkout lacks the hostile attributes: %q", got)
	}
	if m := marks(); m != "" {
		t.Errorf("the reader checkout ran a driver: %s", m)
	}
	for key, cmd := range map[string]string{
		"filter.evil.clean": "touch /desk/evil-clean; cat", "filter.evil.smudge": "touch /desk/evil-smudge; cat",
		"filter.evil.process": "touch /desk/evil-process", "diff.evil.textconv": "touch /desk/evil-textconv; cat",
		"diff.evil.command": "touch /desk/evil-diff", "merge.evil.driver": "touch /desk/evil-merge", "diff.external": "touch /desk/evil-external",
	} {
		mustRun(t, "docker", "exec", desk, "/usr/bin/git", "config", "--file", "/workspace/shop-web/.git/config", key, cmd)
	}
	mustRun(t, "docker", "exec", desk, "sh", "-c", "echo more >> /workspace/shop-web/README.md")
	deskRead(t, desk, "/workspace/shop-web/README.md")
	mustRun(t, "docker", "exec", desk, "grep", "-r", "shop", "/workspace/shop-web/README.md")
	for _, args := range [][]string{{"status", "--short"}, {"diff"}, {"diff", "--stat"}, {"log", "-p", "-1"}, {"show", "HEAD"}, {"add", "README.md"}, {"checkout", "HEAD", "--", "README.md"}} {
		if out, err := runCmd("docker", append([]string{"exec", "-w", "/workspace/shop-web", desk, "git"}, args...)...); err != nil {
			t.Errorf("git %v on the desk: %v: %s", args, err, out)
		}
	}
	if m := marks(); m != "" {
		t.Errorf("git on the desk ran the repository's drivers: %s", m)
	}
	mustRun(t, "docker", "exec", desk, "sh", "-c", "echo more >> /workspace/shop-web/README.md")
	_, _ = runCmd("docker", "exec", "-w", "/workspace/shop-web", desk, "/usr/bin/git", "diff")
	_, _ = runCmd("docker", "exec", "-w", "/workspace/shop-web", desk, "/usr/bin/git", "add", "README.md")
	if marks() == "" {
		t.Error("plain git ran no driver either, so the check above proves nothing")
	}
	l.cancel(t)
}
