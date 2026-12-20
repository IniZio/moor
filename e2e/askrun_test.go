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
	Delivery   string `json:"delivery"`
	TaskSpec   *struct {
		Text string `json:"text"`
	} `json:"task_spec"`
}

type askRun struct {
	pt   *portal
	db   *store.Store
	src  repoSource
	id   domain.TaskID
	desk string
}

// grokRule is the settings' rule that lets the grok harness reach its model, and its credential's value, a sign-in's
// session key.
func grokRule(key string) (rule string, secret map[string]string) {
	return "  grok:\n    hosts: [api2.cursor.sh]\n    credential: grok\n    inject: {header: Authorization, form: \"Bearer {secret}\"}\n" +
			"    allow: \"*\"\n    box_env: {GROK_SESSION_TOKEN: placeholder}\n",
		map[string]string{"grok/value": key}
}

// grokKey is the session key in a grok key file: the file itself, or the key field of a grok sign-in's auth.json.
func grokKey(raw []byte) string {
	var auth map[string]struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(raw, &auth) == nil && auth["cursor::session"].Key != "" {
		return auth["cursor::session"].Key
	}
	return strings.TrimSpace(string(raw))
}

// startAskRun starts prompt on a real grok, as Mia, or as an event when byEvent, on a portal with env added.
func startAskRun(t *testing.T, prompt string, byEvent bool, env ...string) askRun {
	tokenFile := os.Getenv("MOOR_REALRUN_GROK_KEY_FILE")
	if os.Getenv(dockerEnv) != "1" || tokenFile == "" {
		t.Skip("the ask run needs MOOR_TEST_DOCKER=1 and MOOR_REALRUN_GROK_KEY_FILE")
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
	rule, secret := grokRule(grokKey(raw))
	doc := strings.Replace(appSettings(fakeURL), "harness: standin\n", "", 1)
	doc = strings.Replace(doc, "rules:\n", "rules:\n"+rule, 1)
	pt.saveSettings(t, src.settings(doc, ""), appSecrets(t, keyFile), checkoutSecret, secret)
	pt.call(t, "PUT", "/api/me/keys/grok", map[string]string{"value": secret["grok/value"]}, nil)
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
			Event: domain.Event{Source: "schedule", Group: "greeting", Rev: "1"}, Prompt: prompt, Harness: "grok",
		})
	} else {
		_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: repo, Prompt: prompt, By: "Mia", Harness: "grok", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	}
	must(t, err)
	if got, err := db.Load(context.Background(), id); err != nil || got.Harness != "grok" {
		t.Fatalf("the task runs on %q (%v), want grok", got.Harness, err)
	}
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

// waitAsk waits for the agent's one ask to hold the task in waiting. The tool returned at once, so nothing on the desk
// holds the ask.
func (r askRun) waitAsk(t *testing.T) askRow {
	var asks []askRow
	eventually(t, 10*time.Minute, "the agent asked", func() bool {
		asks = r.asks(t)
		return len(asks) == 1
	})
	eventually(t, time.Minute, "the task waiting", func() bool { return r.state(t) == "waiting" })
	t.Logf("ask %d %s: %q; task %s", asks[0].ID, asks[0].Key, asks[0].Text, r.state(t))
	return asks[0]
}

func (r askRun) answer(t *testing.T, ask askRow, text string) {
	var answered askRow
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/asks/"+strconv.FormatInt(ask.ID, 10)+"/answer", map[string]string{"answer": text}, &answered)
	t.Logf("answered: %+v; task %s", answered, r.state(t))
	if answered.Delivery != "delivered" {
		t.Errorf("the answer was not typed to the agent: %+v", answered)
	}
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

// A grok agent asks with the ask tool, a person answers on the task's API, and the answer typed into its terminal
// reaches the pushed README and the result.
func TestAGrokAgentAsksAndItsResultNamesTheAnswer(t *testing.T) {
	r := startAskRun(t, askPrompt, false)
	r.answer(t, r.waitAsk(t), "howdy")
	t.Logf("screen after the answer:\n%s", screen(t, r.pt, r.id))
	r.finished(t)
}

func TestAnAskOfATaskAnEventStartedEndsItUnansweredAtItsExpiry(t *testing.T) {
	r := startAskRun(t, askPrompt, true, "PORTAL_ASK_EXPIRY=90s")
	r.waitAsk(t)
	t0 := time.Now()
	eventually(t, 5*time.Minute, "the task unanswered", taskIs(t, r.db, r.id, domain.Unanswered))
	ended, err := r.db.Load(context.Background(), r.id)
	must(t, err)
	t.Logf("ended %s after %s: %q; the portal says %s", ended.State, time.Since(t0).Round(time.Second), ended.Failure, r.state(t))
	eventually(t, time.Minute, "the agent stopped", func() bool { return deskProcs(t, r.desk, "^grok ") == "" })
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
