package e2e

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/runner"
	"github.com/IniZio/moor/internal/task"
)

var (
	launchLabel = regexp.MustCompile(`"` + regexp.QuoteMeta(runner.LaunchLabel) + `":"([^"]+)"`)
	launchURL   = regexp.MustCompile(`MOOR_MCP_URL=\S+\?launch=(\S+)`)
)

// launchOf is the launch the desk's wrapper labelled the session with, and the one the stand-in's MCP URL names.
func launchOf(t *testing.T, desk string) (label, url string) {
	t.Helper()
	got, _ := runCmd("docker", "exec", desk, "hc", "get", "task", "--json")
	if m := launchLabel.FindStringSubmatch(got); m != nil {
		label = m[1]
	}
	env, _ := runCmd("docker", "exec", desk, "bash.real", "-c",
		`for p in /proc/[0-9]*; do grep -qs lib/harness/standin "$p/cmdline" && tr '\0' '\n' < "$p/environ"; done`)
	if m := launchURL.FindStringSubmatch(env); m != nil {
		url = m[1]
	}
	return label, url
}

// A harness killed while its agent asks: the desk's wrapper launches it again under a new launch with a new MCP URL,
// and the runner types that launch the restart line once its tools are listed, and never the prompt again.
func TestAKilledHarnessIsRelaunchedAndGetsTheRunnersRestartLineOnce(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moore2e-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, gitKey)
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(modelDoc, "")}, nil)
	keyFile := dir + "/runner.key"
	id := joined(t, pt, runnerBin, keyFile)
	start(t, "runner", nil, runnerBin, append([]string{
		"-portal", "ws://" + pt.addr + "/runner/link", "-id", id, "-key", keyFile, "-prefix", prefix,
	}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, id) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	svc := task.New(db, clock{}, standinTasks)
	tid, err := db.NextTaskID(context.Background())
	must(t, err)
	prompt := "Fix the checkout, marker 7c2e."
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: tid, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: prompt, By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, tid, domain.Running))
	desk := prefix + "-" + string(tid) + "-desk"
	promptTyped(t, desk, prompt, prompt)
	label, url := launchOf(t, desk)
	if label == "" || label != url {
		t.Fatalf("the first launch is labelled %q and its MCP URL names %q, want one launch", label, url)
	}

	mustRun(t, "docker", "exec", desk, "bash.real", "-c", "echo 1 > /share/ask/pending && pkill -KILL -f 'bash.real /usr/local/lib/harness/[s]tandin'")
	var label2, url2 string
	eventually(t, time.Minute, "the harness launched again", func() bool {
		label2, url2 = launchOf(t, desk)
		return url2 != "" && url2 != url
	})
	if label2 != url2 || label2 == label {
		t.Fatalf("the relaunch is labelled %q and its MCP URL names %q, want one new launch after %q", label2, url2, label)
	}
	restartNote := domain.NoteText(domain.PhasePrompt, runner.RestartNote)
	eventually(t, time.Minute, "the restart line noted", func() bool { return strings.Contains(strings.Join(taskNotes(t, db, tid), "\n"), restartNote) })
	var heard string
	eventually(t, time.Minute, "the stand-in heard the restart line", func() bool {
		heard, _ = runCmd("docker", "exec", desk, "cat", "/desk/heard.log")
		return strings.Contains(heard, runner.RestartLine)
	})
	time.Sleep(3 * time.Second)
	heard = mustRun(t, "docker", "exec", desk, "cat", "/desk/heard.log")
	if strings.Count(heard, runner.RestartLine) != 1 || strings.Count(heard, prompt) != 1 {
		t.Errorf("the stand-in heard %q, want the prompt once and then the runner's restart line once", heard)
	}
	for _, n := range taskNotes(t, db, tid) {
		if strings.Contains(n, runner.ToolsLate) {
			t.Errorf("a line went at its deadline, before its launch listed the tools: %q", n)
		}
	}

	_, err = svc.Cancel(context.Background(), tid)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}
