package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
