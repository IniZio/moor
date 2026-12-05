package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
)

// listedTerms records each task whose MCP client listed the tools, as the runner would hear it.
type listedTerms struct {
	holderTerms
	mu     sync.Mutex
	listed []string
}

func (l *listedTerms) ToolsListed(_ context.Context, id domain.TaskID, launch string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listed = append(l.listed, string(id)+" "+launch)
	return nil
}

func (l *listedTerms) heard() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.listed)
}

func toolsPortal(t *testing.T, terms Terminals) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: terms, Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return timedServer(t, h)
}

// heardTerms passes each task whose MCP client listed the tools to heard, in the order the runner hears them.
type heardTerms struct {
	holderTerms
	heard chan string
}

func (h heardTerms) ToolsListed(_ context.Context, id domain.TaskID, launch string) error {
	h.heard <- string(id) + " " + launch
	return nil
}

func TestAPersonListingTheirToolsTellsNoRunner(t *testing.T) {
	terms := heardTerms{heard: make(chan string, 4)}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: newPersonRig()}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Terms: terms,
		Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	if _, err := agent(t, srv, "mia.session").ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	desk, err := mcp.NewClient(&mcp.Implementation{Name: "desk"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/internal/tasks/7/mcp?launch=b2c4", HTTPClient: &http.Client{Transport: bearerTransport{"task.seven"}}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desk.Close() })
	if _, err := desk.ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-terms.heard:
		if got != "7 b2c4" {
			t.Errorf("the runner first heard %q, want only task 7's launch b2c4", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runner never heard task 7 list its tools")
	}
}

func TestATaskListingTheMoorToolsTellsTheReplicaThatHoldsItsLink(t *testing.T) {
	holding := &listedTerms{}
	holder := toolsPortal(t, holding)
	other := &listedTerms{holderTerms: holderTerms{holder: holder.URL}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "desk"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: toolsPortal(t, other).URL + "/internal/tasks/7/mcp?launch=b2c4", HTTPClient: &http.Client{Transport: bearerTransport{"task.seven"}}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	if got := holding.heard(); len(got) != 0 {
		t.Fatalf("heard %q before the client listed the tools", got)
	}
	if _, err := cs.ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(holding.heard()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := holding.heard(); !slices.Equal(got, []string{"7 b2c4"}) || len(other.heard()) != 0 {
		t.Fatalf("the holder heard %q and the other replica %q, want task 7's launch b2c4 once at the holder", got, other.heard())
	}
}
