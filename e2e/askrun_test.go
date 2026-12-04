//go:build realrun

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

const askPrompt = "Add one line to README.md that says which greeting this project uses. Which greeting is the person's " +
	"choice: ask them, offering hello and howdy. Then commit the line on a new branch named greeting, push that branch " +
	"to origin, and publish a result page whose one line names the greeting."

type askRow struct {
	ID         int64  `json:"id"`
	Key        string `json:"key"`
	Text       string `json:"text"`
	Answered   bool   `json:"answered"`
	Answer     string `json:"answer"`
	By         string `json:"by"`
	Superseded bool   `json:"superseded"`
}

type askRun struct {
	pt   *portal
	db   *store.Store
	src  repoSource
	id   domain.TaskID
	desk string
}

// startAskRun starts the ask prompt on a real claude, as Mia, or as an event when byEvent, on a portal with env added.
func startAskRun(t *testing.T, byEvent bool, env ...string) askRun {
	tokenFile := os.Getenv("MOOR_REALRUN_TOKEN_FILE")
	if os.Getenv(dockerEnv) != "1" || tokenFile == "" {
		t.Skip("the ask run needs MOOR_TEST_DOCKER=1 and MOOR_REALRUN_TOKEN_FILE")
	}
	raw, err := os.ReadFile(tokenFile)
	must(t, err)
	dsn, dir := pgtest.SchemaDSN(t), t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn, env: env}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moor-test-ask" + randHex(t, 3)
	t.Cleanup(func() { leftBehind(t, prefix) })
	src := startFixture(t, dir)
	pt.start(t)
	rule, cred := modelRule(strings.TrimSpace(string(raw)))
	doc := strings.Replace(appSettings(t, fakeURL, keyFile), "harness: standin\n", "", 1)
	doc = strings.Replace(strings.Replace(doc, "rules:\n", "rules:\n"+rule, 1), "credentials:\n", "credentials:\n"+cred, 1)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(doc, "")}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	t.Cleanup(func() {
		if got, err := db.Load(context.Background(), domain.TaskID("1")); err == nil {
			t.Logf("at the end task %s is %s: %q", got.ID, got.State, got.Failure)
		}
	})
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	repo, svc := domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, task.New(db, clock{}, task.Config{})
	if byEvent {
		_, err = svc.StartByEvent(context.Background(), task.EventInput{
			ID: id, Repo: repo, Spec: domain.Spec{Name: "Greeting", File: "tasks/greeting.yaml"},
			Event: domain.Event{Source: "schedule", Group: "greeting", Rev: "1"}, Prompt: askPrompt,
		})
	} else {
		_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: repo, Prompt: askPrompt, By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	}
	must(t, err)
	t.Logf("portal=http://%s task=%s prefix=%s", pt.addr, id, prefix)
	return askRun{pt: pt, db: db, src: src, id: id, desk: prefix + "-" + string(id) + "-desk"}
}

func (r askRun) asks(t *testing.T) []askRow {
	var got struct {
		Asks []askRow `json:"asks"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(r.id)+"/asks", nil, &got)
	return got.Asks
}

func (r askRun) state(t *testing.T) string {
	var snap snapshot
	r.pt.call(t, "GET", "/api/tasks/"+string(r.id), nil, &snap)
	return snap.Task.State
}

// waitAsk waits for the agent's ask to hold the task in waiting with the ask process alive on the desk.
func (r askRun) waitAsk(t *testing.T) askRow {
	var asks []askRow
	eventually(t, 10*time.Minute, "the agent asked", func() bool {
		asks = r.asks(t)
		return len(asks) == 1
	})
	eventually(t, time.Minute, "the task waiting with the ask held", func() bool {
		return r.state(t) == "waiting" && deskProcs(t, r.desk, "/usr/local/bin/ask ") != ""
	})
	t.Logf("ask %d %s: %q; task %s", asks[0].ID, asks[0].Key, asks[0].Text, r.state(t))
	return asks[0]
}

func (r askRun) answer(t *testing.T, ask askRow, text string) {
	var answered askRow
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/asks/"+strconv.FormatInt(ask.ID, 10)+"/answer", map[string]string{"answer": text}, &answered)
	t.Logf("answered: %+v; task %s", answered, r.state(t))
}

// finished waits for the task to end and checks the pushed README and the result both carry howdy.
func (r askRun) finished(t *testing.T) {
	ended := waitEnd(t, r.db, r.id, 15*time.Minute)
	var snap snapshot
	r.pt.call(t, "GET", "/api/tasks/"+string(r.id), nil, &snap)
	readme, _ := runCmd("docker", "exec", r.src.name, "git", "--git-dir", sourceRepo, "show", "greeting:README.md")
	t.Logf("ended %s; README.md on greeting:\n%s", ended.State, readme)
	if !strings.Contains(strings.ToLower(readme), "howdy") {
		t.Errorf("the pushed README does not hold the answer howdy")
	}
	if len(snap.Versions) == 0 || !strings.Contains(strings.ToLower(snap.Versions[len(snap.Versions)-1].Line), "howdy") {
		t.Errorf("the result does not name the answer howdy")
	}
	t.Logf("asks at the end: %+v", r.asks(t))
}

func TestAnInteractiveAgentAsksAndOutlivesAKill(t *testing.T) {
	r := startAskRun(t, false)
	r.waitAsk(t)
	old := deskProcs(t, r.desk, "/usr/local/bin/ask ")
	out, err := exec.Command("docker", "exec", r.desk, "pkill", "-KILL", "-f", "^claude --setting-sources").CombinedOutput()
	t.Logf("held before the kill: %s; pkill claude: %v %s", old, err, out)
	eventually(t, 2*time.Minute, "claude relaunched with --resume", func() bool { return deskProcs(t, r.desk, "claude.*--resume") != "" })
	var now string
	eventually(t, 5*time.Minute, "the relaunched agent holds an ask of its own", func() bool {
		now = deskProcs(t, r.desk, "/usr/local/bin/ask ")
		return now != "" && now != old
	})
	asks := r.asks(t)
	t.Logf("after the relaunch: task %s, ask processes %q, asks %+v\nprocs:\n%s", r.state(t), now, asks, deskProcs(t, r.desk, ""))
	if strings.Contains(now, strings.Fields(old)[0]+" ") || strings.Count(now, "/usr/local/bin/ask ") != 1 {
		t.Errorf("ask processes after the relaunch %q, want only the new agent's, not %q", now, old)
	}
	for i, a := range asks {
		if a.Superseded != (i < len(asks)-1) || a.Answered {
			t.Errorf("asks %+v, want every ask but the last superseded and the last open", asks)
		}
	}
	r.answer(t, asks[len(asks)-1], "howdy")
	r.finished(t)
}

func TestATerminalLineAnswersAnInteractiveAsk(t *testing.T) {
	r := startAskRun(t, false)
	r.waitAsk(t)
	time.Sleep(3 * time.Second)
	for _, line := range []string{"\x1b", "howdy"} {
		b, _ := json.Marshal(map[string]string{"text": line})
		post(t, r.pt, "/api/tasks/"+string(r.id)+"/input", b)
		time.Sleep(3 * time.Second)
	}
	eventually(t, 2*time.Minute, "the ask answered from the terminal", func() bool {
		a := r.asks(t)
		return len(a) > 0 && a[0].Answered && a[0].By == "terminal"
	})
	t.Logf("answered from the terminal: %+v; task %s", r.asks(t), r.state(t))
	r.finished(t)
}

func TestAnAskOfATaskAnEventStartedEndsItUnansweredAtItsExpiry(t *testing.T) {
	r := startAskRun(t, true, "PORTAL_ASK_EXPIRY=90s")
	r.waitAsk(t)
	t0 := time.Now()
	eventually(t, 5*time.Minute, "the task unanswered", taskIs(t, r.db, r.id, domain.Unanswered))
	ended, err := r.db.Load(context.Background(), r.id)
	must(t, err)
	t.Logf("ended %s after %s: %q; the portal says %s", ended.State, time.Since(t0).Round(time.Second), ended.Failure, r.state(t))
	eventually(t, time.Minute, "the agent stopped", func() bool { return deskProcs(t, r.desk, "^claude ") == "" })
	time.Sleep(10 * time.Second)
	if got, _ := r.db.Load(context.Background(), r.id); got.State != domain.Unanswered {
		t.Errorf("after the agent stopped the task is %s, want unanswered", got.State)
	}
	if a := r.asks(t); len(a) != 1 || a[0].Answered {
		t.Errorf("asks %+v, want the one ask left unanswered", a)
	}
	t.Logf("screen at the end:\n%s", screen(t, r.pt, r.id))
}

// deskProcs lists the desk's processes whose command matches the pattern, or all of them for an empty one.
func deskProcs(t *testing.T, desk, pattern string) string {
	t.Helper()
	args := []string{"exec", desk, "ps", "-eo", "pid,args"}
	if pattern != "" {
		args = []string{"exec", desk, "pgrep", "-af", "--", pattern}
	}
	out, _ := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out))
}
