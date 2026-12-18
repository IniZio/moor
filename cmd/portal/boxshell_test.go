package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

func dialShellAs(addr string, id domain.TaskID, person, origin string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{userHeader: {person}, "Origin": {origin}}
	c, resp, err := websocket.Dial(ctx, "ws://"+addr+"/api/tasks/"+string(id)+"/box-shell?cols=100&rows=30", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		return nil, resp, fmt.Errorf("dial: %w", err)
	}
	return c, resp, nil
}

func dialShell(t *testing.T, addr string, id domain.TaskID) *websocket.Conn {
	t.Helper()
	c, resp, err := dialShellAs(addr, id, "Mia", "http://"+addr)
	if err != nil {
		t.Fatalf("dial the Box shell: %v %v", err, resp)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

func TestABoxShellTypesIntoTheTasksBoxAndClosingTheTabEndsIt(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	id, m := runningTask(t, p)
	if n := notice(t, dialShell(t, p.addr, id)); n.Ended != "this task has no Box main" {
		t.Fatalf("a shell before the task has a Box said %+v", n)
	}
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	c := dialShell(t, p.addr, id)
	typeKeys(t, c, "pwd\r")
	if got := string(nextMsg(t, c, websocket.MessageBinary)); got != "echo:pwd\r" {
		t.Fatalf("the shell printed %q", got)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	eventually(t, "closing the tab ended the shell", m.host.shellsEnded)
}

func TestABoxShellOnAnotherReplicaHopsToTheOneHoldingTheLink(t *testing.T) {
	t.Parallel()
	dsn := pgtest.SchemaDSN(t)
	p := startReplica(t, dsn, "127.0.0.1:0")
	other := startReplica(t, dsn, "127.0.0.1:0")
	id, _ := runningTask(t, p)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	c := dialShell(t, other.addr, id)
	typeKeys(t, c, "ls\r")
	if got := string(nextMsg(t, c, websocket.MessageBinary)); got != "echo:ls\r" {
		t.Fatalf("through the hop the shell printed %q", got)
	}
}

func TestACrossSiteBoxShellIsRefusedAndATaskWithoutASessionSaysSo(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0")
	p.withRepos()
	id := p.startTask("Fix the checkout")
	if _, resp, err := dialShellAs(p.addr, id, "Mia", "https://evil.example.com"); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a cross-site shell got %v %v", err, resp)
	}
	if n := notice(t, dialShell(t, p.addr, id)); n.Ended != "the task has no live session" {
		t.Fatalf("a waiting task's shell said %+v", n)
	}
}
