package e2e

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// A task with no forge actions on a private repository meets the forge refusal, and its desk's MCP tool lists it.
func TestTheRefusedToolListsAForgeRefusalToItsOwnTaskAlone(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fakeURL, keyFile := fakeGitHub(t, dir)
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moormc-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	src := startSource(t, dir, mintedToken)
	pt.start(t)
	pt.call(t, "PUT", "/api/settings", map[string]any{"base": 0, "text": src.settings(appSettings(t, fakeURL, keyFile), "github")}, nil)
	keyPath := dir + "/runner.key"
	mid := joined(t, pt, runnerBin, keyPath)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", keyPath, "-prefix", prefix}, src.runnerArgs()...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	t.Cleanup(db.Close)
	svc := task.New(db, clock{}, standinTasks)
	startTask := func(forge []domain.ForgeGrant) domain.TaskID {
		id, err := db.NextTaskID(context.Background())
		must(t, err)
		_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Look around", By: "Mia", Forge: forge})
		must(t, err)
		return id
	}

	refused := startTask(nil)
	eventually(t, 3*time.Minute, "the ungranted task running", taskIs(t, db, refused, domain.Running))
	playTools(t, prefix+"-"+string(refused)+"-desk", call("box_start", map[string]any{"name": "main"})+
		call("box_exec", map[string]any{"name": "main", "command": "git clone -q http://" + src.addr + "/example-org/shop-web.git /tmp/shop-web"})+held, 2)
	t.Run("the refused tool lists the forge refusal to the task's own token", func(t *testing.T) { refusalListed(t, pt, src, refused) })
	t.Run("another task's token and no token get 401", func(t *testing.T) { otherTokensRefused(t, pt, refused) })
	t.Run("the desk image has no refused binary", func(t *testing.T) {
		if out, err := runCmd("docker", "run", "--rm", "--entrypoint", "sh", image("desk"), "-c", "command -v refused || ls /usr/local/bin/refused"); err == nil {
			t.Errorf("the desk image holds %s", out)
		}
	})
	_, err = svc.Cancel(context.Background(), refused)
	must(t, err)
	mustRun(t, "docker", "exec", src.name, "sh", "-c", "echo 2s > /tmp/late")

	granted := startTask([]domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}})
	eventually(t, 3*time.Minute, "the granted task running", taskIs(t, db, granted, domain.Running))
	desk := prefix + "-" + string(granted) + "-desk"
	checkoutLanded(t, desk)
	t.Run("the desk calls the tool through its proxy", func(t *testing.T) { toolThroughTheDesk(t, desk, src) })
	removeKept(t, prefix)
}

// checkoutLanded waits for the checkout beside the session to write its marker, the last thing it does, so the runner
// starts nothing more for the task's tree. It must land before the stand-in ends: a task that stops running has its
// Box proxy refuse the checkout's fetch.
func checkoutLanded(t *testing.T, desk string) {
	t.Helper()
	eventually(t, time.Minute, "the checkout beside the session", func() bool {
		_, err := runCmd("docker", "exec", desk, "test", "-f", "/workspace/shop-web/.git/moor-checkout")
		return err == nil
	})
}

// removeKept removes what the ended session keeps for the keep window.
func removeKept(t *testing.T, prefix string) {
	t.Helper()
	left := leftBehind(t, prefix)
	t.Logf("a session that ends keeps its desk for the keep window, so the test removed %d containers, %d networks and %d volumes", len(left["container"]), len(left["network"]), len(left["volume"]))
	if again := remaining(t, prefix); len(again) != 0 {
		t.Errorf("still on the host after the removal: %v", again)
	}
}

func mcpEndpoint(pt *portal, id domain.TaskID) string {
	return "http://" + pt.addr + "/internal/tasks/" + string(id) + "/mcp"
}

func refusalListed(t *testing.T, pt *portal, src repoSource, id domain.TaskID) {
	var listed string
	eventually(t, 30*time.Second, "the refusal listed by the refused tool", func() bool {
		listed = callTool(t, mcpEndpoint(pt, id), taskToken(t, id), "refused", nil)
		return strings.Contains(listed, src.addr)
	})
	if !strings.Contains(listed, "forge not granted") {
		t.Errorf("the refused tool lists:\n%s", listed)
	}
}

func otherTokensRefused(t *testing.T, pt *portal, id domain.TaskID) {
	for name, token := range map[string]string{"another task's": taskToken(t, id+"9"), "none": ""} {
		if code := rawToolCall(t, mcpEndpoint(pt, id), token); code != http.StatusUnauthorized {
			t.Errorf("%s token: status %d, want 401", name, code)
		}
	}
}

// toolThroughTheDesk has the stand-in call the refused tool the way a harness does, through the desk proxy with the
// placeholder token. Its task refused nothing.
func toolThroughTheDesk(t *testing.T, desk string, src repoSource) {
	deskWrite(t, desk, "/desk/script", "tool refused\n")
	deskWrite(t, desk, "/desk/go", "")
	var played string
	eventually(t, time.Minute, "the stand-in's tool call through the desk proxy", func() bool {
		played, _ = runCmd("docker", "exec", desk, "cat", "/desk/play.out")
		return strings.Contains(played, "tool refused rc=")
	})
	if !strings.Contains(played, "tool refused rc=0 ") || !strings.Contains(played, "no refused requests so far") || strings.Contains(played, src.addr) {
		t.Errorf("the stand-in's record:\n%s", played)
	}
}

// taskToken is the token the portal mints for a task's desk, from the test portal's secret key.
func taskToken(t *testing.T, id domain.TaskID) string {
	t.Helper()
	secret, err := base64.StdEncoding.DecodeString(secretKey)
	must(t, err)
	key, err := hkdf.Key(sha256.New, secret, nil, "moor proxy tokens", 32)
	must(t, err)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("task\x00" + string(id)))
	return "task." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r) //nolint:wrapcheck // the client reports it
}

// callTool calls a tool with args as an MCP client does and gives the text the model reads.
func callTool(t *testing.T, endpoint, token, name string, args map[string]any) string {
	t.Helper()
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
	must(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	must(t, err)
	var b strings.Builder
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

func rawToolCall(t *testing.T, endpoint, token string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"refused","arguments":{}}}`))
	must(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}
