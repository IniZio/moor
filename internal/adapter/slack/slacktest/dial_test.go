package slacktest

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func dialTry(raw string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, raw, nil)
	if err != nil {
		return nil, resp, fmt.Errorf("dial %s: %w", raw, err)
	}
	return ws, resp, nil
}

func dialRaw(t *testing.T, raw string) *websocket.Conn {
	t.Helper()
	ws, _, err := dialTry(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}
