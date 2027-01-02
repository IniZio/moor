package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
	"github.com/IniZio/moor/internal/wire"
)

// commandMemory keeps commands for a held Box box-1.
func commandMemory(t *testing.T) *tasktest.Memory {
	t.Helper()
	m := tasktest.NewMemory()
	if b, err := m.MakeBox(context.Background(), domain.Box{Owner: "mia", Name: "api", State: domain.HeldBoxRunning}); err != nil || b.Key != "box-1" {
		t.Fatalf("made %+v, %v", b, err)
	}
	return m
}

func keptCommands(t *testing.T, m *tasktest.Memory) []domain.BoxCommand {
	t.Helper()
	got, err := m.BoxCommands(context.Background(), "box-1")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestACommandOfAPersonsAgentIsKeptWithItsClientAndItsEnd(t *testing.T) {
	m := commandMemory(t)
	_, b, srv := personExec(t, domain.HeldBoxRunning, wire.BoxExecResult{}, func(_ *Config, d *Deps) { d.BoxCommands = m })
	if text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "make\n test", "wait_seconds": 0}); isErr {
		t.Fatal(text)
	}
	waitFor(t, func() bool { return len(keptCommands(t, m)) == 1 })
	if c := keptCommands(t, m)[0]; c.N != 4 || c.By == "" || c.Client != "agent" || c.Command != "make test" || c.Phase != domain.CommandRunning {
		t.Errorf("kept %+v", c)
	}
	b.result = wire.BoxExecResult{Ended: true, ExitCode: 2}
	if text, isErr := asPerson(t, srv, "mia.session", "box_exec_wait", map[string]any{"name": "api", "exec": 4}); isErr {
		t.Fatal(text)
	}
	waitFor(t, func() bool { return keptCommands(t, m)[0].Phase == domain.CommandEnded })
	if c := keptCommands(t, m)[0]; c.Code != 2 || c.EndedAt.IsZero() {
		t.Errorf("after its end kept %+v", c)
	}
}

// hungCommands never answers a write before its context ends.
type hungCommands struct{ noCommands }

type noCommands = BoxCommands

func (hungCommands) StartBoxCommand(ctx context.Context, _ domain.TaskID, _ domain.BoxCommand) error {
	<-ctx.Done()
	return errors.New("the store hangs")
}

func (hungCommands) EndBoxCommand(ctx context.Context, _ domain.BoxExec, _ domain.CommandPhase, _ int, _ time.Time) error {
	<-ctx.Done()
	return errors.New("the store hangs")
}

func TestAStoreThatHangsNeitherFailsNorHoldsACommand(t *testing.T) {
	_, _, srv := personExec(t, domain.HeldBoxRunning, ended, func(_ *Config, d *Deps) { d.BoxCommands = hungCommands{} })
	began := time.Now()
	text, isErr := asPerson(t, srv, "mia.session", "box_exec", map[string]any{"name": "api", "command": "echo hi"})
	if isErr || took(text) != "hi\nexit 0 after Ts\n" || time.Since(began) >= keepWithin {
		t.Errorf("error %v, %q after %v", isErr, text, time.Since(began))
	}
}

func TestAClientIsNamedByItsUserAgentWhenItsRequestCarriesNoName(t *testing.T) {
	for agent, want := range map[string]string{"claude-code/2.1.4 (cli)": "Claude Code", "python-httpx/0.27": "An agent", "": "An agent"} {
		req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: http.Header{"User-Agent": {agent}}}}
		if got := agentWords(domain.BoxCommand{Client: clientOf(req)}); got != want {
			t.Errorf("%q reads %q, want %q", agent, got, want)
		}
	}
}

// commandPages is a portal at now with kai's Box api, where his Claude Code runs one command and ended others.
func commandPages(t *testing.T, state domain.HeldBoxState, now time.Time, commands ...domain.BoxCommand) http.Handler {
	t.Helper()
	m, k := commandMemory(t), kaisBox()
	k.boxes[0].State = state
	for _, c := range commands {
		c.By, c.Client = "kai@example.com", "claude-code"
		if err := m.StartBoxCommand(context.Background(), "box-1", c); err != nil {
			t.Fatal(err)
		}
		if c.Phase != domain.CommandRunning {
			_ = m.EndBoxCommand(context.Background(), domain.BoxExec{Key: "box-1", N: c.N}, c.Phase, c.Code, c.EndedAt)
		}
	}
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: k, BoxCommands: m, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestTheBoxPageShowsWhatRunsAndWhatRanAndTheCommandsToWhoMayEnterAlone(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	h := commandPages(t, domain.HeldBoxRunning, at.Add(time.Hour),
		domain.BoxCommand{N: 1, Command: "make lint", StartedAt: at, EndedAt: at.Add(72 * time.Second), Phase: domain.CommandEnded},
		domain.BoxCommand{N: 2, Command: "make test TOKEN=hush", StartedAt: at.Add(time.Minute), EndedAt: at.Add(2 * time.Minute), Phase: domain.CommandEnded, Code: 2},
		domain.BoxCommand{N: 3, Command: "make serve", StartedAt: at.Add(3 * time.Minute), Phase: domain.CommandRunning})
	mine := get(h, "/boxes/api", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's page", mine, "Claude Code for you", "make serve", "since Jan 2, 09:03", "Last commands", "make test TOKEN=hush", "exit 2", "make lint", "1m 12s", "passed")
	hers := get(h, "/boxes/1", "text/html", "mia@example.com").Body.String()
	wantIn(t, "Mia's page", hers, "Claude Code for kai", "since Jan 2, 09:03", "Last commands", "exit 2", "Jan 2, 09:01")
	if strings.Contains(hers, "make ") || strings.Contains(hers, "hush") {
		t.Error("Mia, who may not enter the Box, reads its commands")
	}
	wantIn(t, "the Boxes list", get(h, "/boxes", "text/html", "mia@example.com").Body.String(), "Claude Code is using it")
}

func TestAnAgentBetweenCommandsStillUsesTheBoxForFiveMinutes(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	done := domain.BoxCommand{N: 1, Command: "make lint", StartedAt: at, EndedAt: at, Phase: domain.CommandEnded}
	for _, c := range []struct {
		state domain.HeldBoxState
		after time.Duration
		uses  bool
	}{{domain.HeldBoxRunning, 5 * time.Minute, true}, {domain.HeldBoxRunning, 5*time.Minute + time.Second, false}, {domain.HeldBoxAsleep, 0, false}} {
		h := commandPages(t, c.state, at.Add(c.after), done)
		list := get(h, "/boxes", "text/html", "kai@example.com").Body.String()
		page := get(h, "/boxes/api", "text/html", "kai@example.com").Body.String()
		if strings.Contains(list, "is using it") != c.uses || strings.Contains(page, "Nobody is in this Box now.") == c.uses {
			t.Errorf("%s, %v after its last command: want in use %v on the list and the page", c.state, c.after, c.uses)
		}
	}
}

func TestTheBoxPageListsAnOpenShellTabUntilItCloses(t *testing.T) {
	g, _ := boxPageRig(t, domain.HeldBoxRunning)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(g.srv.URL, "http")+"/api/boxes/api/shell", &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"kai@example.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	page := func() string {
		_, body := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
		return body
	}
	eventually(t, "kai's Shell tab on the page", func() bool { return strings.Contains(page(), "Shell tab · main") })
	if strings.Contains(page(), "has ssh open") {
		t.Error("a Shell tab reads as ssh")
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the Shell tab gone", func() bool { return !strings.Contains(page(), "Shell tab · main") })
}
