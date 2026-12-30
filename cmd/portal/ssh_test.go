package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const personKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// dialSSH dials the carrier's route for name as person, none when empty, and gives the refusal's status and line.
func dialSSH(addr, name, person string) (*websocket.Conn, int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{}
	if person != "" {
		h.Set(userHeader, person)
	}
	c, resp, err := websocket.Dial(ctx, "ws://"+addr+"/api/ssh/"+name+"?"+url.Values{"key": {personKey}}.Encode(), &websocket.DialOptions{HTTPHeader: h})
	if err == nil {
		return c, http.StatusSwitchingProtocols, ""
	}
	if resp == nil {
		return nil, 0, err.Error()
	}
	b, _ := io.ReadAll(resp.Body)
	return nil, resp.StatusCode, string(b)
}

func TestSSHCarriesBytesToTheBoxItNamesWithThePersonsKey(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	id, _ := runningTask(t, p)
	p.do(boxReq(id, p.taskToken(string(id)))).has(t, http.StatusOK, `"box":"started"`)
	c, code, why := dialSSH(p.addr, "t"+string(id)+".moor", "Mia")
	if c == nil {
		t.Fatalf("dial t%s.moor: %d %q", id, code, why)
	}
	defer func() { _ = c.CloseNow() }()
	if got := string(nextMsg(t, c, websocket.MessageBinary)); got != "box main key "+personKey+"\n" {
		t.Fatalf("the Box's SSH server first got %q", got)
	}
	if err := c.Write(context.Background(), websocket.MessageBinary, []byte("SSH-2.0-OpenSSH_9.9\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := string(nextMsg(t, c, websocket.MessageBinary)); got != "echo:SSH-2.0-OpenSSH_9.9\r\n" {
		t.Fatalf("the bytes came back as %q", got)
	}
}

func TestSSHWithNoSignInIsRefused(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	id, _ := runningTask(t, p)
	if _, code, _ := dialSSH(p.addr, "t"+string(id)+".moor", ""); code != http.StatusUnauthorized {
		t.Fatalf("ssh with no sign-in got %d, want 401", code)
	}
}

// A name that is no Box and a Box of a task nobody has get the same one sentence, so a name tells nothing.
func TestSSHToAnUnknownNameSaysOneSentence(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	p.withRepos()
	for _, name := range []string{"t999999.moor", "web.moor", "t12-Web!.moor"} {
		_, code, why := dialSSH(p.addr, url.PathEscape(name), "Mia")
		if code != http.StatusNotFound || strings.TrimSpace(why) != "no Box "+name+", or you may not enter it" {
			t.Errorf("ssh %s: %d %q", name, code, why)
		}
	}
}

// A task that has not started has no Box to enter, and ssh says so rather than that the name is unknown.
func TestSSHToATaskWithoutABoxYetSaysSo(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	p.withRepos()
	id := p.startTask("Fix the checkout")
	_, code, why := dialSSH(p.addr, "t"+string(id)+".moor", "Mia")
	if code != http.StatusConflict || strings.TrimSpace(why) != "the Box has not started yet" {
		t.Fatalf("ssh into a waiting task: %d %q", code, why)
	}
}
