package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/tmaxmax/go-sse"
)

// The pace of a stream. A stream reads the database every pollEvery, which is the path that always works, and
// speaks every keepAliveEvery so that a proxy keeps it open and the page knows it is alive. The task list redraws
// its ages every ageEvery.
const (
	pollEvery      = time.Second
	keepAliveEvery = 15 * time.Second
	ageEvery       = time.Minute
	retryAfter     = 3 * time.Second
	rowsPerRead    = 500
)

// openStream turns the request into a server-sent event stream and sends the first bytes at once, so the client
// sees it open. A stream lives as long as the page, so the server's write deadline is lifted for it. go-sse frames
// the events and reads the Last-Event-ID the client sends again after a drop.
func openStream(w http.ResponseWriter, r *http.Request) (*sse.Session, error) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, fmt.Errorf("lift the write deadline: %w", err)
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	sess, err := sse.Upgrade(w, r)
	if err != nil {
		return nil, fmt.Errorf("upgrade to a stream: %w", err)
	}
	hello := &sse.Message{Retry: retryAfter}
	hello.AppendComment("open")
	if err := send(sess, hello); err != nil {
		return nil, err
	}
	return sess, nil
}

func send(sess *sse.Session, m *sse.Message) error {
	if err := sess.Send(m); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	if err := sess.Flush(); err != nil {
		return fmt.Errorf("flush: %w", err)
	}
	return nil
}

// alive is a named event, not a comment, because an EventSource listener never sees a comment and the page must
// tell a quiet stream from one a sleep or a network change cut without a word. An event with no data is dropped.
func alive(sess *sse.Session) error {
	m := &sse.Message{Type: sse.Type("alive")}
	m.AppendData("1")
	return send(sess, m)
}

// pumpEvery runs step at once and then every `every`, and idle every keepAliveEvery, until the client leaves, the
// server shuts down or one of them fails. The client leaving is not a failure.
func pumpEvery(ctx context.Context, every time.Duration, step func(context.Context) error, idle func(context.Context) error) error {
	if err := step(ctx); err != nil {
		return err
	}
	poll, keep := time.NewTicker(every), time.NewTicker(keepAliveEvery)
	defer poll.Stop()
	defer keep.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
			err = step(ctx)
		case <-keep.C:
			err = idle(ctx)
		}
		if err != nil {
			return err
		}
	}
}
