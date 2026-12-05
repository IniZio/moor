package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

type sessionBearer struct {
	next  http.RoundTripper
	token string
}

func (b sessionBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.next.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("send %s: %w", r.URL.Path, err)
	}
	return resp, nil
}

func (rig *signInRig) signedIn(t *testing.T, login string) *visitor {
	t.Helper()
	v := rig.visitor(t)
	if done := v.signIn(login); done.status != http.StatusOK {
		t.Fatalf("%s signs in: %d %s", login, done.status, done.body)
	}
	return v
}

// agent connects the person's own agent to the portal's /mcp with their session as its bearer.
func (v *visitor) agent(t *testing.T) *mcp.ClientSession {
	t.Helper()
	u, err := url.Parse(v.rig.url)
	must(t, err)
	var token string
	for _, c := range v.c.Jar.Cookies(u) {
		if c.Name == "__Host-moor_session" {
			token = c.Value
		}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agent"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: v.rig.url + "/mcp", HTTPClient: &http.Client{Transport: sessionBearer{v.c.Transport, token}}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	must(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func (v *visitor) tool(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := v.agent(t).CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	must(t, err)
	text, _ := res.Content[0].(*mcp.TextContent)
	return text.Text, res.IsError
}

func TestAPersonsOwnAgentStartsListsAndReadsTasksWithinTheirSightOverMCP(t *testing.T) {
	rig := startSignIn(t, "github", "-user", benUser, "-user", cyUser, "-installed", "example-org/docs-site")
	mia, ben, cy := rig.signedIn(t, "mia"), rig.signedIn(t, "ben"), rig.signedIn(t, "cy")
	id := startOnShopWeb(t, rig, mia)
	args := map[string]any{"repository": "example-org/shop-web", "prompt": "Add a coupon field", "key": "e2e-1"}
	first, isErr := mia.tool(t, "task_start", args)
	again, _ := mia.tool(t, "task_start", args)
	if isErr || first != again || !strings.Contains(first, " is queued on example-org/shop-web") {
		t.Fatalf("a keyed start sent twice: error %v, %q then %q", isErr, first, again)
	}
	list, _ := mia.tool(t, "task_list", nil)
	cyList, _ := cy.tool(t, "task_list", nil)
	benStart, benRefused := ben.tool(t, "task_start", args)
	cyRead, cyRefused := cy.tool(t, "result_read", map[string]any{"task": id})
	miaRead, miaRefused := mia.tool(t, "result_read", map[string]any{"task": id})
	for what, ok := range map[string]bool{
		"mia lists the task from the form and the one from the key": strings.Count(list, "\n") == 2 && strings.Contains(list, id+"\tqueued\t") && strings.Contains(list, "key-"),
		"ben, who reads shop-web, is refused a start":               benRefused && benStart == benLine+"\n",
		"cy, who reaches docs-site only, lists nothing":             cyList == "no tasks\n",
		"cy reads no result of mia's task":                          cyRefused && cyRead == "task "+id+" not found\n",
		"mia reads no result of a task no runner took":              !miaRefused && miaRead == "task "+id+" is queued: waiting for a machine. Read again later.\n",
	} {
		if !ok {
			t.Error(what + ": no")
		}
	}
}

// A person's own agent, on a service token, sees the question a task's agent asked, answers it with the answer typed
// into the stand-in's terminal, and reads the result the stand-in then published, without the task's page.
func TestAPersonsOwnAgentAnswersATasksAskAndReadsItsResultOverMCP(t *testing.T) {
	backend := s3mem.New()
	must(t, backend.CreateBucket("moor"))
	bucket := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(bucket.Close)
	l := newLazyTask(t, lazyOpts{env: []string{
		"PORTAL_BLOBS_ENDPOINT=" + bucket.URL, "PORTAL_BLOBS_BUCKET=moor", "PORTAL_BLOBS_REGION=us-east-1",
		"PORTAL_BLOBS_ACCESS_KEY=test-access", "PORTAL_BLOBS_SECRET_KEY=test-secret", "PORTAL_KEEP_WINDOW=30s",
	}})
	var minted struct{ Token string }
	l.pt.call(t, "POST", "/api/service-tokens", map[string]string{"name": "e2e"}, &minted)
	endpoint, id := "http://"+l.pt.addr+"/mcp", string(l.id)
	desk := l.name("desk")
	deskWrite(t, desk, "/desk/page.html", "<h1>The greeting is howdy</h1>")
	playTools(t, desk, call("ask", map[string]any{"question": "Which greeting?", "options": []string{"hello", "howdy"}})+
		"wait moor answer to ask\npublish /desk/page.html The greeting is howdy\n"+held, 1)
	eventually(t, time.Minute, "the task waiting", taskIs(t, l.db, l.id, domain.Waiting))

	want := "ask 1\tquestion\topen\n> Which greeting?\noptions: \"hello\" | \"howdy\"\n"
	if got := callTool(t, endpoint, minted.Token, "ask_list", map[string]any{"task": id}); got != want {
		t.Fatalf("ask_list: %q, want %q", got, want)
	}
	if got := callTool(t, endpoint, minted.Token, "ask_answer", map[string]any{"task": id, "ask": 1, "answer": "howdy"}); got != "ask 1 answered: howdy\nTyped to the agent.\n" {
		t.Errorf("ask_answer: %q", got)
	}
	eventually(t, time.Minute, "the stand-in heard the answer", func() bool {
		played, _ := runCmd("docker", "exec", desk, "cat", "/desk/play.out")
		return strings.Contains(played, "heard moor answer to ask")
	})
	prefix := "task " + id + " version 1\nline: The greeting is howdy\n"
	eventually(t, time.Minute, "the result read", func() bool {
		return strings.HasPrefix(callTool(t, endpoint, minted.Token, "result_read", map[string]any{"task": id}), prefix)
	})
	if got := callTool(t, endpoint, minted.Token, "ask_list", map[string]any{"task": id}); !strings.HasPrefix(got, "ask 1\tquestion\tanswered\n") {
		t.Errorf("ask_list after the answer: %q", got)
	}
	eventually(t, time.Minute, "the task done", taskIs(t, l.db, l.id, domain.Done))
	eventually(t, 3*time.Minute, "the done task released", func() bool { return len(remaining(t, l.prefix)) == 0 })
}
