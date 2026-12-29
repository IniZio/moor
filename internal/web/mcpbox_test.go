package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// taskTokens gives each task its own token.
type taskTokens map[domain.TaskID]string

func (k taskTokens) VerifyTask(id domain.TaskID, token string) bool {
	return token != "" && k[id] == token
}

// noBlocked lists no refused requests: its interface is named like its method, so an alias embeds it.
type blockedIface = BlockedRequests

type noBlocked struct{ blockedIface }

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("send %s: %w", r.URL.Path, err)
	}
	return resp, nil
}

// mcpPortal serves the portal as production does, with boxes for task 7, in state, its tools' progress every 20ms and
// its server's timeouts at 100ms.
func mcpPortal(t *testing.T, boxes Boxes, state domain.State) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", BoxProgress: 20 * time.Millisecond, RelinkWait: 300 * time.Millisecond}, Deps{
		Boxes: boxes, TaskTokens: taskTokens{"7": "task.seven", "8": "task.eight"}, Blocked: noBlocked{},
		Terms: holderTerms{}, Tasks: oneTask{t: domain.Task{ID: "7", State: state}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

// desk connects to task 7's MCP server with token as its bearer; progress gets the notifications it is sent.
func desk(t *testing.T, srv *httptest.Server, token string, progress func(*mcp.ProgressNotificationParams)) (*mcp.ClientSession, error) {
	t.Helper()
	opts := &mcp.ClientOptions{}
	if progress != nil {
		opts.ProgressNotificationHandler = func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { progress(r.Params) }
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "desk"}, opts).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/internal/tasks/7/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, nil
}

// callTool calls tool as task 7's desk and gives the text the model reads and whether it is marked an error.
func callTool(t *testing.T, srv *httptest.Server, tool string, args map[string]any) (string, bool) {
	t.Helper()
	cs, err := desk(t, srv, "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	return textOf(t, cs, &mcp.CallToolParams{Name: tool, Arguments: args})
}

func textOf(t *testing.T, cs *mcp.ClientSession, p *mcp.CallToolParams) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), p)
	if err != nil {
		t.Fatalf("%s: %v", p.Name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d parts", p.Name, len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: %#v", p.Name, res.Content[0])
	}
	return text.Text, res.IsError
}

func TestBoxListGivesEachBoxOfTheTaskWithItsState(t *testing.T) {
	b := &fakeBoxes{boxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}, {Name: "web", State: domain.BoxStopped}}}
	text, isErr := callTool(t, mcpPortal(t, b, domain.Running), "box_list", nil)
	if isErr || text != "main ready\nweb stopped\n" {
		t.Errorf("error %v, text %q", isErr, text)
	}
	b.boxes = nil
	if text, isErr := callTool(t, mcpPortal(t, b, domain.Running), "box_list", nil); isErr || text != "this task has no Box yet\n" {
		t.Errorf("no Box: error %v, text %q", isErr, text)
	}
}

func TestBoxStopStopsTheNamedBoxAndRefusesANameTheTaskNeverMade(t *testing.T) {
	b := &fakeBoxes{}
	text, isErr := callTool(t, mcpPortal(t, b, domain.Running), "box_stop", map[string]any{"name": "web"})
	if isErr || text != "web stopped\n" || len(b.stopped) != 1 || b.stopped[0] != "web" || b.asked[0] != "7" {
		t.Fatalf("error %v, text %q, stopped %v of %v", isErr, text, b.stopped, b.asked)
	}
	b.err = fmt.Errorf("box of 7: %w: the task has no Box db", domain.ErrBadBoxName)
	if text, isErr := callTool(t, mcpPortal(t, b, domain.Running), "box_stop", map[string]any{"name": "db"}); !isErr || !strings.Contains(text, "the task has no Box db") {
		t.Errorf("an unknown name: error %v, text %q", isErr, text)
	}
	if text, isErr := callTool(t, mcpPortal(t, &fakeBoxes{}, domain.Running), "box_stop", map[string]any{"name": "Web!"}); !isErr || !strings.Contains(text, "is not a lower-case letter") {
		t.Errorf("a bad name: error %v, text %q", isErr, text)
	}
}

func TestBoxStopOnAReplicaWithoutTheLinkHopsToTheOneThatHoldsIt(t *testing.T) {
	far := &fakeBoxes{}
	holder := httptest.NewServer(boxServer(t, far, ""))
	defer holder.Close()
	near := &fakeBoxes{}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		Boxes: near, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: holderTerms{holder: holder.URL}, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	text, isErr := callTool(t, srv, "box_stop", map[string]any{"name": "web"})
	if isErr || text != "web stopped\n" || len(far.stopped) != 1 || far.stopped[0] != "web" || len(near.stopped) != 0 {
		t.Errorf("error %v, text %q; the holder stopped %v, this replica %v", isErr, text, far.stopped, near.stopped)
	}
}

// A waiting task's agent may carry on with work its ask does not hold up, so its Boxes still take calls.
func TestAWaitingTasksAgentStartsAndExecsInItsBoxes(t *testing.T) {
	b := &fakeBoxes{
		reply: wire.BoxAnswer{Box: wire.BoxStarted, Tree: "/workspace"}, result: wire.BoxExecResult{Ended: true, Head: "hi\n", Bytes: 3},
		boxes: []domain.NamedBox{{Name: "web", State: domain.BoxReady}},
	}
	srv := mcpPortal(t, b, domain.Waiting)
	if text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "web"}); isErr || !strings.HasPrefix(text, "web ready in ") {
		t.Errorf("box_start: error %v, text %q", isErr, text)
	}
	if text, isErr := callTool(t, srv, "box_exec", map[string]any{"name": "web", "command": "echo hi"}); isErr || !strings.Contains(text, "hi\n") {
		t.Errorf("box_exec: error %v, text %q", isErr, text)
	}
}

func TestTheBoxToolsOfAStoppedOrEndedTaskSayItInPlainText(t *testing.T) {
	for _, state := range []domain.State{domain.Done, domain.Cancelled, domain.Unanswered} {
		b := &fakeBoxes{boxes: []domain.NamedBox{{Name: "web", State: domain.BoxStopped}}}
		srv := mcpPortal(t, b, state)
		for tool, args := range map[string]map[string]any{
			"box_list": nil, "box_stop": {"name": "web"}, "box_start": {"name": "web"}, "box_port": {"name": "web", "port": 3000},
			"box_exec": {"name": "web", "command": "true"}, "box_exec_wait": {"name": "web", "exec": 4}, "box_exec_kill": {"name": "web", "exec": 4},
		} {
			text, isErr := callTool(t, srv, tool, args)
			if !isErr || !strings.Contains(text, "The task has no live session. It is "+state.String()+".") {
				t.Errorf("%s of a %s task: error %v, text %q", tool, state, isErr, text)
			}
		}
		if len(b.asked) != 0 {
			t.Errorf("a %s task's Box was asked of: %v", state, b.asked)
		}
	}
}

func TestOnlyTheTasksOwnTokenReachesItsBoxTools(t *testing.T) {
	b := &fakeBoxes{boxes: []domain.NamedBox{{Name: "web", State: domain.BoxReady}}}
	srv := mcpPortal(t, b, domain.Running)
	for name, token := range map[string]string{"no token": "", "another task's token": "task.eight"} {
		if _, err := desk(t, srv, token, nil); err == nil || !strings.Contains(err.Error(), "Unauthorized") {
			t.Errorf("%s connected: %v", name, err)
		}
		for _, call := range []string{`"box_stop","arguments":{"name":"web"}`, `"box_exec_kill","arguments":{"name":"web","exec":4}`} {
			if code := rawCall(t, srv, token, call); code != http.StatusUnauthorized {
				t.Errorf("%s, %s: status %d, want 401", name, call, code)
			}
		}
	}
	if len(b.asked) != 0 {
		t.Errorf("a Box was asked of without the task's token: %v", b.asked)
	}
}

// rawCall posts a tools/call of call, a tool's name and arguments, with token as its bearer, and gives the status.
func rawCall(t *testing.T, srv *httptest.Server, token, call string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/internal/tasks/7/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":`+call+`}}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: bearerTransport{token}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestBoxStartSaysWhenTheBoxIsReadyAndWhereItsWorkTreeIs(t *testing.T) {
	b := &fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted, Tree: "/workspace"}}
	srv := mcpPortal(t, b, domain.Running)
	text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "web", "fresh": true})
	if isErr || !regexp.MustCompile(`^web ready in \d+\.\ds, /workspace\n$`).MatchString(text) {
		t.Errorf("error %v, text %q", isErr, text)
	}
	if len(b.names) != 1 || b.names[0] != "web" || !b.fresh[0] || b.reasons[0] != "box_start web --fresh" {
		t.Errorf("started %v fresh %v for %q", b.names, b.fresh, b.reasons)
	}
	cases := map[string]struct {
		reply wire.BoxAnswer
		text  string
		isErr bool
	}{
		"running":      {wire.BoxAnswer{Box: wire.BoxRunning, Tree: "/workspace"}, "web already running, /workspace\n", false},
		"failed":       {wire.BoxAnswer{Box: wire.BoxFailed, Reason: "pull registry.example.org/box:9: not found"}, "pull registry.example.org/box:9: not found\n", true},
		"setup failed": {wire.BoxAnswer{Box: wire.BoxStarted, SetupFailed: "make setup\nE: no package left-pad"}, "web started but its setup failed, its last lines:\nmake setup\nE: no package left-pad\n", true},
	}
	for name, c := range cases {
		b.reply = c.reply
		if text, isErr := callTool(t, srv, "box_start", map[string]any{"name": "web"}); text != c.text || isErr != c.isErr {
			t.Errorf("%s: error %v, text %q, want %v, %q", name, isErr, text, c.isErr, c.text)
		}
	}
	b.reply = wire.BoxAnswer{Box: wire.BoxStarted, Restarted: true}
	if text, _ := callTool(t, srv, "box_start", map[string]any{"name": "web"}); !strings.HasSuffix(text, ", /workspace\nBox restarted, earlier processes are gone\n") {
		t.Errorf("a restarted Box: %q", text)
	}
}

func TestAFifthBoxGivesTheModelTheFourLinesAsAnError(t *testing.T) {
	lines := domain.BoxLimitRefusal("e", []domain.BoxName{domain.MainBox, "web", "db", "api"})
	b := &fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxFailed, Reason: lines}}
	text, isErr := callTool(t, mcpPortal(t, b, domain.Running), "box_start", map[string]any{"name": "e"})
	if !isErr || text != lines || strings.Count(text, "\n") != 4 {
		t.Errorf("error %v, text:\n%s", isErr, text)
	}
}

func TestASlowBoxStartTellsTheDeskItStillWaits(t *testing.T) {
	b := slowBoxes{&fakeBoxes{reply: wire.BoxAnswer{Box: wire.BoxStarted}}, 300 * time.Millisecond}
	progress := make(chan *mcp.ProgressNotificationParams, 100)
	cs, err := desk(t, mcpPortal(t, b, domain.Running), "task.seven", func(p *mcp.ProgressNotificationParams) {
		progress <- p
	})
	if err != nil {
		t.Fatal(err)
	}
	p := &mcp.CallToolParams{Name: "box_start", Arguments: map[string]any{"name": "web"}}
	p.SetProgressToken("start-1")
	if text, isErr := textOf(t, cs, p); isErr || !strings.HasPrefix(text, "web ready in ") {
		t.Fatalf("error %v, text %q", isErr, text)
	}
	var got []*mcp.ProgressNotificationParams
	for len(progress) > 0 {
		got = append(got, <-progress)
	}
	if len(got) < 3 {
		t.Fatalf("%d progress notifications during a 300ms start told every 20ms", len(got))
	}
	for i, n := range got {
		if n.ProgressToken != "start-1" || n.Progress != float64(i+1) || !strings.HasPrefix(n.Message, "Box web starting, ") {
			t.Errorf("notification %d: %+v", i, n)
		}
	}
}

func TestBoxPortGivesTheAddressEveryBoxOfTheTaskReaches(t *testing.T) {
	srv := mcpPortal(t, &fakeBoxes{boxes: []domain.NamedBox{{Name: "web", State: domain.BoxStopped}}}, domain.Running)
	cases := map[string]struct {
		args  map[string]any
		text  string
		isErr bool
	}{
		"a Box of the task": {map[string]any{"name": "web", "port": 3000}, "http://web:3000\nreachable from every Box of this task. " +
			"A person cannot open it: take a screenshot in a Box and publish it. A person watches the Box's screen on the task's Screen tab.\n", false},
		"a name the task never made": {map[string]any{"name": "db", "port": 5432}, "this task has no Box db; box_start it\n", true},
		"port 0":                     {map[string]any{"name": "web", "port": 0}, "0 is not a port: give 1 to 65535\n", true},
		"port 65536":                 {map[string]any{"name": "web", "port": 65536}, "65536 is not a port: give 1 to 65535\n", true},
	}
	for name, c := range cases {
		if text, isErr := callTool(t, srv, "box_port", c.args); text != c.text || isErr != c.isErr {
			t.Errorf("%s: error %v, text %q, want %v, %q", name, isErr, text, c.isErr, c.text)
		}
	}
}
