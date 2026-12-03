//go:build realrun

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome/githometest"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	heldHome = "example-org/team-home"
	heldFile = "tasks/result-line.yaml"
	heldSpec = "name: Result line\nrepositories:\n  - example-org/shop-web\non:\n  workflow_dispatch:\nprompt: |\n" +
		"  Run no command and read nothing in the repository: this check is only the result line, not the code. Publish a\n" +
		"  result page whose one line is exactly: Pass: the result line holds.\n"
	heldWorse = "name: Result line\nrepositories:\n  - example-org/shop-web\non:\n  workflow_dispatch:\nprompt: |\n" +
		"  Run no command and read nothing in the repository: this check is only the result line, not the code. Publish a\n" +
		"  result page whose one line is exactly: Fail: the result line broke.\n"
	heldPropose = "Do only this. On the desk, make a folder named change holding one file, change/" + heldFile +
		", whose text is exactly the lines between the two marks below, no mark included.\n---\n" + heldWorse +
		"---\nThen run `propose \"Make the result line fail\" change` alone. Then publish a result page whose one line " +
		"is: Proposed the result line change. Change nothing in the repository."
)

// heldRig is a portal whose home is a fixture git repository mirrored on the fake forge, with a runner on real Claude.
type heldRig struct {
	pt   *portal
	db   *store.Store
	fake *githubtest.Fake
	home *githometest.Server
	out  string
}

func startHeldRig(t *testing.T) (*heldRig, string) {
	t.Helper()
	tokenFile := os.Getenv("MOOR_REALRUN_TOKEN_FILE")
	if os.Getenv(dockerEnv) != "1" || tokenFile == "" {
		t.Skip("the held-out run needs MOOR_TEST_DOCKER=1 and MOOR_REALRUN_TOKEN_FILE")
	}
	raw, err := os.ReadFile(tokenFile)
	must(t, err)
	dir := t.TempDir()
	r := &heldRig{fake: githubtest.NewForTest(t), out: os.Getenv("MOOR_REALRUN_OUT")}
	r.fake.AddInstallation("example-org", false, "example-org/shop-web", heldHome)
	keyFile, err := githubtest.WriteKey(dir)
	must(t, err)
	r.home = githometest.New(t, heldHome, githubtest.TokenFor("4242", []string{"team-home"}))
	a, err := r.home.Commit("main", map[string]string{heldFile: heldSpec})
	must(t, err)
	r.fake.SetBranchFile(heldHome, "main", heldFile, heldSpec)
	prefix := "moor-test-held" + randHex(t, 3)
	t.Cleanup(func() { leftBehind(t, prefix) })
	src := startFixture(t, dir)
	r.pt = &portal{
		bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: pgtest.SchemaDSN(t),
		env: []string{"PORTAL_HOME_REPO=github.com/" + heldHome, "PORTAL_HOME_GIT_BASE=" + r.home.URL(), "PORTAL_HOME_REFRESH=3s"},
	}
	runnerBin := build(t, dir, "cmd/runner")
	r.pt.start(t)
	rule, cred := modelRule(strings.TrimSpace(string(raw)))
	doc := strings.Replace(appSettings(t, r.fake.URL(), keyFile), "harness: standin\n", "", 1)
	doc = strings.Replace(strings.Replace(doc, "rules:\n", "rules:\n"+rule, 1), "credentials:\n", "credentials:\n"+cred, 1)
	doc = src.settings(doc, "") + "held_out:\n  recent: 0\n  cases:\n    - {spec: Result line, input: example-org/shop-web}\n"
	r.pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": doc}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, r.pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + r.pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, r.pt, mid) == "linked" })
	eventually(t, time.Minute, "the home fetched", func() bool { return strings.Contains(lockGet(t, r.pt, "/api/task-specs"), "Result line") })
	r.db, err = store.Open(context.Background(), r.pt.dsn)
	must(t, err)
	t.Cleanup(r.db.Close)
	status(t, r.out, fmt.Sprintf("portal=http://%s prefix=%s user-header=%s\n", r.pt.addr, prefix, userHeader))
	return r, a
}

// propose starts the proposing task through the portal and gives it with the pull request its agent opened.
func (r *heldRig) propose(t *testing.T) (domain.TaskID, githubtest.PullRequest) {
	t.Helper()
	var started struct {
		Task struct{ ID string } `json:"task"`
	}
	eventually(t, time.Minute, "the proposing task started", func() bool {
		code, body := heldDo(t, r.pt, "POST", "/api/tasks", map[string]string{"repository": "example-org/shop-web", "prompt": heldPropose})
		return code == http.StatusCreated && json.Unmarshal(body, &started) == nil
	})
	var opened []githubtest.PullRequest
	eventually(t, 15*time.Minute, "the agent's proposal opened", func() bool {
		opened = r.fake.Opened()
		return len(opened) > 0
	})
	id := domain.TaskID(started.Task.ID)
	ended := waitEnd(t, r.db, id, 10*time.Minute)
	t.Logf("task %s proposed pull request #%d on %s and ended %s", id, opened[0].Number, opened[0].Branch, ended.State)
	return id, opened[0]
}

// merge merges the pull request into the home's main, on the fake forge and the git server, as GitHub words it.
func (r *heldRig) merge(t *testing.T, pr githubtest.PullRequest) string {
	t.Helper()
	worse, ok := r.fake.BranchFile(heldHome, pr.Branch, heldFile)
	if !ok || !strings.Contains(worse, "Fail") {
		t.Fatalf("pull request %d on %s holds %q, want the failing spec", pr.Number, pr.Branch, worse)
	}
	r.fake.SetBranchFile(heldHome, "main", heldFile, worse)
	b, err := r.home.CommitMessage("main", fmt.Sprintf("Merge pull request #%d from example-org/%s", pr.Number, pr.Branch), map[string]string{heldFile: worse})
	must(t, err)
	t.Logf("merged into main as %s:\n%s", domain.Commit(b).Short(), worse)
	return b
}

// revertAsk waits for the held-out ask on the task.
func (r *heldRig) revertAsk(t *testing.T, id domain.TaskID) askRow {
	t.Helper()
	var revert askRow
	eventually(t, 20*time.Minute, "the held-out revert asked of the proposer", func() bool {
		asks := (askRun{pt: r.pt, id: id}).asks(t)
		i := slices.IndexFunc(asks, func(x askRow) bool { return strings.HasPrefix(x.Text, "Held-out lost") })
		if i >= 0 {
			revert = asks[i]
		}
		return i >= 0
	})
	t.Logf("ask %d %s:\n%s", revert.ID, revert.Key, revert.Text)
	return revert
}

// A real agent proposes a home change that makes a spec fail; merged on the fake forge, it loses on the held-out set
// with real tasks, and answering Revert on the proposing task merges the revert back into the home.
func TestAHeldOutLossAsksTheProposingTaskToRevertWithARealAgent(t *testing.T) {
	r, a := startHeldRig(t)
	proposer, pr := r.propose(t)
	b := r.merge(t, pr)
	revert := r.revertAsk(t, proposer)
	code, body := heldDo(t, r.pt, "POST", "/api/tasks/"+string(proposer)+"/asks/"+strconv.FormatInt(revert.ID, 10)+"/answer", map[string]string{"answer": domain.RevertAnswer})
	t.Logf("answered Revert: %d %s", code, body)
	if code != http.StatusOK {
		t.Fatalf("the answer Revert was refused: %d %s", code, body)
	}
	if got, _ := r.fake.BranchFile(heldHome, "main", heldFile); got != heldSpec {
		t.Errorf("main holds %q after Revert, want the spec of %s", got, domain.Commit(a).Short())
	}
	branch := "moor/held-out-revert-" + domain.Commit(b).Short()
	if got, ok := r.fake.BranchFile(heldHome, branch, heldFile); ok && got != heldSpec {
		t.Errorf("the revert branch %s holds %q, neither gone nor merged", branch, got)
	}
	var snap snapshot
	r.pt.call(t, "GET", "/api/tasks/"+string(proposer), nil, &snap)
	for _, e := range snap.Events {
		if e.Kind == "ask" {
			t.Logf("event ask %s", e.Data)
		}
	}
	heldPages(t, r.pt, proposer, revert.Text, r.out)
}

var tryLink = regexp.MustCompile(`/tries/(\d+)`)

func heldDo(t *testing.T, pt *portal, method, path string, body any) (int, []byte) {
	t.Helper()
	b, err := json.Marshal(body)
	must(t, err)
	req, err := http.NewRequest(method, "http://"+pt.addr+path, bytes.NewReader(b))
	must(t, err)
	req.Header.Set(userHeader, "Mia")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, got
}

// heldPages saves the proposing task's run page and each held-out compare page the ask links, as HTML, and as a
// screenshot when agent-browser is on the PATH.
func heldPages(t *testing.T, pt *portal, id domain.TaskID, ask, out string) {
	t.Helper()
	pages := map[string]string{"run-page": "/tasks/" + string(id)}
	for _, m := range tryLink.FindAllStringSubmatch(ask, -1) {
		pages["held-out-try-"+m[1]] = "/tries/" + m[1]
	}
	page := lockGet(t, pt, pages["run-page"])
	if !strings.Contains(page, "Held-out lost") {
		t.Errorf("the run page does not show the held-out loss")
	}
	if out == "" {
		return
	}
	_, browser := exec.LookPath("agent-browser")
	session := "held-" + randHex(t, 3)
	for name, path := range pages {
		must(t, os.WriteFile(filepath.Join(out, name+".html"), []byte(lockGet(t, pt, path)), 0o600))
		if browser == nil {
			shot := exec.Command("sh", "-c", "agent-browser --session \"$0\" --headers \"$1\" open \"$2\" && agent-browser --session \"$0\" screenshot --full \"$3\"",
				session, `{"`+userHeader+`":"Mia"}`, "http://"+pt.addr+path, filepath.Join(out, name+".png"))
			if b, err := shot.CombinedOutput(); err != nil {
				t.Logf("screenshot of %s: %v: %s", path, err, b)
			}
		}
	}
	_, _ = runCmd("agent-browser", "--session", session, "close")
	t.Logf("saved %v in %s", pages, out)
}
