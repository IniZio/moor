package main

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/adapter/link"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// A replica told to stop closes every runner link it holds at once, with a going-away close, while its HTTP drain
// still waits on a request. The runner can then link to another replica without waiting for this one to exit.
func TestAStoppingReplicaClosesItsLinksBeforeItsDrain(t *testing.T) {
	t.Parallel()
	p, term := servedReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	m := enrol(t, p, "host-a")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	held, err := net.Dial("tcp", p.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	c, _, err := link.Dial(ctx, link.AgentConfig{URL: "ws://" + p.addr + "/runner/link", Runner: domain.RunnerID(m.id), Key: m.key, Build: "test"})
	if err != nil {
		t.Fatal(err)
	}
	closed := endOf(ctx, c)
	went := time.Now()
	go term()
	var ce websocket.CloseError
	select {
	case err := <-closed:
		if !errors.As(err, &ce) || ce.Code != websocket.StatusGoingAway || ce.Reason != "portal shutting down" {
			t.Fatalf("the link ended with %v, want a going-away close that says the portal is shutting down", err)
		}
	case <-ctx.Done():
		t.Fatal("the link stayed open")
	}
	if waited := time.Since(went); waited >= time.Second {
		t.Fatalf("the link closed %v after the stop, once the one-second drain was over, want at once", waited)
	}
}

// A replica told to stop with no request in flight still tells its runner it is going away, so it relinks at once.
func TestAnIdleReplicaThatStopsTellsItsRunnerItIsGoingAway(t *testing.T) {
	t.Parallel()
	p, term := servedReplica(t, pgtest.DSN(t), "127.0.0.1:0")
	m := enrol(t, p, "host-a")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := link.Dial(ctx, link.AgentConfig{URL: "ws://" + p.addr + "/runner/link", Runner: domain.RunnerID(m.id), Key: m.key, Build: "test"})
	if err != nil {
		t.Fatal(err)
	}
	closed := endOf(ctx, c)
	go term()
	var ce websocket.CloseError
	select {
	case err := <-closed:
		if !errors.As(err, &ce) || ce.Code != websocket.StatusGoingAway {
			t.Fatalf("the link ended with %v, want a going-away close", err)
		}
	case <-ctx.Done():
		t.Fatal("the link stayed open")
	}
}

// endOf reads the link's frames, as the runner end does, and gives the error that ends it.
func endOf(ctx context.Context, c *websocket.Conn) <-chan error {
	c.SetReadLimit(-1)
	ended := make(chan error, 1)
	go func() {
		for {
			if _, _, err := c.Read(ctx); err != nil {
				ended <- err
				return
			}
		}
	}()
	return ended
}
