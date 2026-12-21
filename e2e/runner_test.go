package e2e

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// standinTasks starts tasks, as the portal does, on the stand-in launcher the desk image holds for tests.
var standinTasks = task.Config{Harnesses: func(context.Context) (domain.Harnesses, error) {
	return func(domain.TaskID) (string, map[string]string) { return "standin", nil }, nil
}}

const settingsDoc = `harness: standin
rules:
  npm:
    hosts: [registry.npmjs.org]
    allow: "*"
`

// modelDoc adds a model rule: only the desk proxy enforces it, and its placeholder goes to the harness session.
const modelDoc = settingsDoc + `  model:
    hosts: [api.anthropic.com]
    credential: model
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: "*"
    box_env: {MODEL_TOKEN: placeholder}
`

// modelKey is the model credential's synthetic value. It is never printed.
const modelKey = "synthetic-model-5e2a"

var joinLine = regexp.MustCompile(`^moor-runner join -portal (\S+) -id (\S+) -token (\S+) -key runner\.key( .+)?$`)

// images are the runner's image flags for the images make images built, under the tag make passes in
// MOOR_IMAGE_TAG.
var images = []string{"-box-image", image("box"), "-desk-image", image("desk"), "-relay-image", image("relay"), "-proxy-image", image("proxy")}

func image(name string) string {
	tag := os.Getenv("MOOR_IMAGE_TAG")
	if tag == "" {
		tag = "dev"
	}
	return "moor-fresh-" + name + ":" + tag
}

type clock struct{}

func (clock) Now() time.Time { return time.Now().UTC() }

// joined enrols a machine through the portal and runs the real join command with a fresh key.
func joined(t *testing.T, pt *portal, runnerBin, keyFile string) string {
	t.Helper()
	var added struct {
		JoinCommand string `json:"join_command"`
	}
	pt.call(t, "POST", "/api/machines", nil, &added)
	m := joinLine.FindStringSubmatch(added.JoinCommand)
	if m == nil {
		t.Fatalf("join command %q", added.JoinCommand)
	}
	out, err := runCmd(runnerBin, "join", "-enrol-only", "-portal", m[1], "-id", m[2], "-token", m[3], "-key", keyFile, "-name", "e2e-"+randHex(t, 4))
	if err != nil {
		t.Fatalf("runner join: %v: %s", err, out)
	}
	return m[2]
}

func machineState(t *testing.T, pt *portal, id string) string {
	var rows struct {
		Machines []struct{ ID, State string } `json:"machines"`
	}
	pt.call(t, "GET", "/api/machines", nil, &rows)
	for _, r := range rows.Machines {
		if r.ID == id {
			return r.State
		}
	}
	return ""
}

func TestATaskRunsOnARealRunnerOutlivesAPortalRestartAndIsCancelled(t *testing.T) {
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
	pt.saveSettings(t, src.settings(modelDoc, ""), checkoutSecret, map[string]string{"model/value": modelKey})
	keyFile := dir + "/runner.key"
	id := joined(t, pt, runnerBin, keyFile)
	start(t, "runner", nil, runnerBin, append([]string{
		"-portal", "ws://" + pt.addr + "/runner/link", "-id", id,
		"-key", keyFile, "-prefix", prefix,
	}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, id) == "linked" })

	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	svc := task.New(db, clock{}, standinTasks)
	tid, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: tid, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: shapedPrompt(), By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, tid, domain.Running))
	checkedOutBeside(t, db, tid)
	if n := len(running(t, prefix)); n != 4 {
		t.Fatalf("%d containers running after the checkout beside the session, want desk, relay and two proxies, and no Box before a shell command", n)
	}
	wakeBox(t, prefix+"-"+string(tid)+"-desk")
	before := running(t, prefix)
	sessionHasThePromptAndTheBox(t, prefix, tid)

	pt.p.stop(t)
	pt.start(t)
	eventually(t, time.Minute, "the machine linked to the new portal", func() bool { return machineState(t, pt, id) == "linked" })
	time.Sleep(3 * time.Second)
	if got, _ := db.Load(context.Background(), tid); got.State != domain.Running || got.Run != 1 {
		t.Fatalf("after the portal restart the task is %s at run %d", got.State, got.Run)
	}
	if after := running(t, prefix); !slices.Equal(before, after) {
		t.Fatalf("the portal restart changed the containers: %v, then %v", before, after)
	}

	_, err = svc.Cancel(context.Background(), tid)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers, networks and volumes removed", func() bool { return len(remaining(t, prefix)) == 0 })
}

func taskIs(t *testing.T, db *store.Store, id domain.TaskID, want domain.State) func() bool {
	showTaskIfFailed(t, db, id)
	return func() bool {
		got, err := db.Load(context.Background(), id)
		must(t, err)
		if got.State == domain.Failed {
			t.Fatalf("the task failed: %s", got.Failure)
		}
		return got.State == want
	}
}

// showTaskIfFailed logs the task's state and notes when the test fails, so a wait that timed out says why the task
// did not move: a queued task's note names what kept each machine from taking it.
func showTaskIfFailed(t *testing.T, db *store.Store, id domain.TaskID) {
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		got, err := db.Load(context.Background(), id)
		if err != nil {
			t.Logf("task %s not read: %v", id, err)
			return
		}
		t.Logf("task %s is %s, its notes:\n%s", id, got.State, strings.Join(taskNotes(t, db, id), "\n"))
	})
}

// sessionHasThePromptAndTheBox reads the environment of the harness the runner started in the desk, and what it heard.
// The desk starts no session itself, so this is the runner's session.
func sessionHasThePromptAndTheBox(t *testing.T, prefix string, id domain.TaskID) {
	t.Helper()
	desk := prefix + "-" + string(id) + "-desk"
	script := `for p in /proc/[0-9]*; do grep -qs standin "$p/cmdline" && tr '\0' '\n' < "$p/environ"; done`
	var env string
	eventually(t, time.Minute, "the harness running in the desk", func() bool {
		out, err := runCmd("docker", "exec", desk, "bash.real", "-c", script)
		env = out
		return err == nil && strings.Contains(out, "MOOR_HARNESS=")
	})
	if strings.Contains(env, "TASK_PROMPT=") {
		t.Errorf("the harness was launched with its prompt, which moor types once it lists the tools")
	}
	promptTyped(t, desk, shapedPrompt(), shapedPrompt())
	for _, want := range []string{"BOX_SSH=rootless@" + prefix + "-" + string(id) + "-box", "MOOR_HARNESS=standin", "MODEL_TOKEN=moor-placeholder-model"} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf("the harness environment lacks %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, modelKey) {
		t.Errorf("the harness environment holds the model credential")
	}
	boxEnv := mustRun(t, "docker", "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", prefix+"-"+string(id)+"-box")
	if strings.Contains(boxEnv, "MODEL_TOKEN") || strings.Contains(boxEnv, modelKey) {
		t.Errorf("the model rule's variable or credential reached the Box")
	}
}
