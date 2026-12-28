package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/wire"
)

// TestABoxThatDidNotAnswerSaysSoInMoorsOwnWords drives the Box route with the faults its default arm meets, each as
// the real path wraps it, and wants moor's sentence with no part of the fault in it.
func TestABoxThatDidNotAnswerSaysSoInMoorsOwnWords(t *testing.T) {
	const cut = "The Box did not answer. Run the command again."
	cases := map[string]struct {
		err  error
		code int
		want string
		raw  string
	}{
		"the link went down": {
			fmt.Errorf("start the Box: box.start: %w", errors.New("link: read frame header: EOF")), http.StatusServiceUnavailable, cut, "read frame header",
		},
		"the link would not open": {
			fmt.Errorf("start the Box: box.start: %w", errors.New("link: open box.start: session shutdown")), http.StatusServiceUnavailable, cut, "session shutdown",
		},
		"the start outlived the ask": {
			fmt.Errorf("start the Box: box main of 7: still starting: %w", context.DeadlineExceeded), http.StatusServiceUnavailable, cut, "deadline",
		},
		"the ask was cancelled": {
			fmt.Errorf("start the Box: box main of 7: still starting: %w", context.Canceled), http.StatusServiceUnavailable, cut, "canceled",
		},
		"the runner failed in Docker": {
			fmt.Errorf("start the Box: box.start: %w", &wire.Error{Code: wire.CodeInternal, Msg: "Error response from daemon: dial tcp 10.0.3.7:2376: connect: connection refused"}),
			http.StatusServiceUnavailable, cut, "10.0.3.7",
		},
		"the runner refused": {
			fmt.Errorf("start the Box: box.start: %w", &wire.Error{Code: wire.CodeRefused, Msg: "the host runs a newer launch of this task"}),
			http.StatusConflict, "the host runs a newer launch of this task", "box.start",
		},
	}
	for name, c := range cases {
		b := &fakeBoxes{token: "task.ok", err: c.err}
		w := askBox(boxServer(t, b, ""), "/internal/tasks/7/box", "task.ok")
		var got struct{ Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != c.code || got.Error != c.want || strings.Contains(got.Error, c.raw) {
			t.Errorf("%s: got %d %q, want %d %q with no %q", name, w.Code, got.Error, c.code, c.want, c.raw)
		}
	}
}
