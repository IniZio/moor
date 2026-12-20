//go:build realrun

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// The steer cells vary one thing at a time against the grok-only steer test: the harness and a review text.
const steerReview = "Check the page against README.md. Fix what fails: the page says in two sentences what this " +
	"repository does, and every claim on it holds in README.md. Publish again."

type steerCell struct{ harness, review string }

func TestSteerCellClaudePlain(t *testing.T) { steerCell{harness: "claude"}.run(t) }
func TestSteerCellGrokPlain(t *testing.T)   { steerCell{harness: "grok"}.run(t) }
func TestSteerCellGrokReview(t *testing.T)  { steerCell{harness: "grok", review: steerReview}.run(t) }

func TestSteerCellClaudeReview(t *testing.T) {
	steerCell{harness: "claude", review: steerReview}.run(t)
}

func (c steerCell) run(t *testing.T) {
	r := c.start(t)
	t0 := time.Now()
	eventually(t, 5*time.Minute, "the task running", taskIs(t, r.db, r.id, domain.Running))
	r.pt.call(t, "POST", "/api/tasks/"+string(r.id)+"/input", map[string]string{"text": steerLine}, nil)
	page, asks := r.settled(t, t0)
	t.Logf("rows:\n%s", steerRows(t, r))
	if c.harness == "claude" {
		t.Logf("claude transcript:\n%s", claudeTools(r.desk))
	}
	t.Logf("propose calls and answers:\n%s", proposeTrail(r.desk))
	if base, err := r.db.LatestTaskSpec(t.Context(), domain.OwnSpecFile(r.id)); err == nil {
		t.Logf("base spec v%d:\n%s", base.N, base.Text)
	}
	for _, a := range asks {
		if a.TaskSpec != nil {
			t.Logf("proposed spec of ask %d:\n%s", a.ID, a.TaskSpec.Text)
		}
	}
	if first := firstLine(page); !strings.Contains(strings.ToLower(first), "marigold") {
		t.Errorf("the page's first line is %q, want marigold", first)
	}
	proposed := false
	for _, a := range asks {
		proposed = proposed || a.TaskSpec != nil && strings.Contains(strings.ToLower(a.TaskSpec.Text), "marigold")
	}
	if !proposed {
		t.Errorf("no task spec proposal holds marigold in asks %+v", asks)
	}
}

// start is startAskRun with the harness and the review text as parameters.
func (c steerCell) start(t *testing.T) askRun {
	if os.Getenv(dockerEnv) != "1" {
		t.Skip("the steer cell needs MOOR_TEST_DOCKER=1")
	}
	keyEnv := map[string]string{"grok": "MOOR_REALRUN_GROK_KEY_FILE", "claude": "MOOR_REALRUN_TOKEN_FILE"}[c.harness]
	raw, err := os.ReadFile(os.Getenv(keyEnv))
	if err != nil {
		t.Skipf("the steer cell needs %s: %v", keyEnv, err)
	}
	dsn, dir := pgtest.SchemaDSN(t), t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moor-test-steer" + randHex(t, 3)
	t.Cleanup(func() { leftBehind(t, prefix) })
	src := startFixture(t, dir)
	pt.start(t)
	var rule, keyName string
	var secret map[string]string
	if c.harness == "grok" {
		rule, secret = grokRule(grokKey(raw))
		keyName = "grok"
	} else {
		rule, secret = modelRule(strings.TrimSpace(string(raw)))
		keyName = "anthropic"
	}
	doc := strings.Replace(appSettings(fakeURL), "harness: standin\n", "", 1)
	doc = strings.Replace(doc, "rules:\n", "rules:\n"+rule, 1)
	pt.saveSettings(t, src.settings(doc, ""), appSecrets(t, keyFile), checkoutSecret, secret)
	pt.call(t, http.MethodPut, "/api/me/keys/"+keyName, map[string]string{"value": secret[keyName+"/value"]}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = task.New(db, clock{}, task.Config{}).StartByPerson(context.Background(), task.StartInput{
		ID:   id,
		Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: steerPrompt, ReviewPrompt: c.review,
		By: "Mia", Harness: c.harness, Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}},
	})
	must(t, err)
	t.Logf("portal=http://%s task=%s prefix=%s cell=%+v", pt.addr, id, prefix, c)
	return askRun{pt: pt, db: db, id: id, desk: prefix + "-" + string(id) + "-desk"}
}

// proposeMarks are what the arguments of a propose call and its answers hold.
var proposeMarks = regexp.MustCompile(`\\?"why\\?"|Proposed a|has problems|give one target|edits or text|do not apply|the same as v`)

// proposeTrail is each place in the harness's session files under the desk's home that holds a propose call's
// arguments or its answer, with what is around it, in the files' order.
func proposeTrail(desk string) string {
	out, err := exec.Command("docker", "exec", desk, "sh", "-c",
		"find /home/node/.grok/agent-host/sessions /home/node/.claude/projects -type f \\( -name '*.jsonl' -o -name 'session.sqlite*' \\) -exec cat {} + 2>/dev/null").Output()
	if err != nil && len(out) == 0 {
		return "no session files: " + err.Error()
	}
	var b strings.Builder
	last := -1
	for _, m := range proposeMarks.FindAllIndex(out, -1) {
		if m[0] < last {
			continue
		}
		from, to := max(0, m[0]-80), min(len(out), m[0]+500)
		fmt.Fprintf(&b, "... %s\n", strings.ReplaceAll(string(out[from:to]), "\n", " "))
		last = to
	}
	return b.String()
}

// steerRows is the task's event rows that tell the story: messages, publishes, asks, moor tool calls and turn notes.
func steerRows(t *testing.T, r askRun) string {
	var snap struct {
		Events []struct {
			At   string          `json:"at"`
			Kind string          `json:"kind"`
			Data json.RawMessage `json:"data"`
		} `json:"events"`
	}
	r.pt.call(t, "GET", "/api/tasks/"+string(r.id), nil, &snap)
	var b strings.Builder
	for _, e := range snap.Events {
		var d struct {
			Text, Role, Held, Name, Status, Line, From, To string
			Version                                        int
		}
		_ = json.Unmarshal(e.Data, &d)
		at := e.At
		if len(at) >= 19 {
			at = at[11:19]
		}
		switch {
		case e.Kind == "tool" && d.Status == "in_progress":
			fmt.Fprintf(&b, "%s tool %s\n", at, d.Name)
		case e.Kind == "message":
			fmt.Fprintf(&b, "%s message %s held=%q: %.160q\n", at, d.Role, d.Held, d.Text)
		case e.Kind == "published":
			fmt.Fprintf(&b, "%s published v%d: %.120q\n", at, d.Version, d.Line)
		case e.Kind == "state":
			fmt.Fprintf(&b, "%s state %s->%s\n", at, d.From, d.To)
		case e.Kind == "note" && !strings.HasPrefix(d.Text, "setup"):
			fmt.Fprintf(&b, "%s note %.100q\n", at, d.Text)
		case e.Kind != "tool" && e.Kind != "note" && e.Kind != "box":
			fmt.Fprintf(&b, "%s %s %.200s\n", at, e.Kind, e.Data)
		}
	}
	return b.String()
}

// claudeTools reads the claude transcript on the desk: which moor tools were deferred, what ToolSearch loaded, the
// moor tools called, and whether the propose description's steering sentence ever reached the model.
func claudeTools(desk string) string {
	out, err := exec.Command("docker", "exec", desk, "sh", "-c", "cat /home/node/.claude/projects/*/*.jsonl").Output()
	if err != nil {
		return "no transcript: " + err.Error()
	}
	var b strings.Builder
	for _, l := range strings.Split(string(out), "\n") {
		var e struct {
			Timestamp  string `json:"timestamp"`
			Attachment *struct {
				Type       string   `json:"type"`
				AddedNames []string `json:"addedNames"`
				Entries    []struct {
					Name string `json:"name"`
				} `json:"entries"`
			} `json:"attachment"`
			Message *struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(l), &e) != nil {
			continue
		}
		at := e.Timestamp
		if len(at) >= 19 {
			at = at[11:19]
		}
		if a := e.Attachment; a != nil && a.Type == "deferred_tools_delta" {
			var moor []string
			for _, n := range a.AddedNames {
				if strings.HasPrefix(n, "mcp__moor__") {
					moor = append(moor, strings.TrimPrefix(n, "mcp__moor__"))
				}
			}
			fmt.Fprintf(&b, "%s deferred moor tools: %v\n", at, moor)
		}
		if a := e.Attachment; a != nil && a.Type == "deferred_tools_record" {
			var names []string
			for _, n := range a.Entries {
				names = append(names, n.Name)
			}
			fmt.Fprintf(&b, "%s loaded: %v\n", at, names)
		}
		if e.Message == nil {
			continue
		}
		var blocks []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		for _, bl := range blocks {
			if bl.Type == "tool_use" && (bl.Name == "ToolSearch" || strings.HasPrefix(bl.Name, "mcp__moor__")) {
				fmt.Fprintf(&b, "%s use %s %.120s\n", at, bl.Name, bl.Input)
			}
		}
	}
	fmt.Fprintf(&b, "steering sentence in transcript: %v; publish description in transcript: %v\n",
		strings.Contains(string(out), "is a person steering"), strings.Contains(string(out), "Publish this task's result"))
	return b.String()
}
