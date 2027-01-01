package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The portal says alive on a quiet stream so a page can tell it is open; a person following it in a terminal
// wants only what happened.
func TestAStreamSayingItIsAlivePrintsOnlyItsEvents(t *testing.T) {
	mux := http.NewServeMux()
	stream := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: alive\ndata: 1\n\n"+body+"event: alive\ndata: 1\n\n")
		}
	}
	mux.Handle("GET /api/tasks/events", stream("event: tasks\ndata: 5.40\n\n"))
	mux.Handle("GET /api/tasks/7/events", stream("id: 1\nevent: row\ndata: {}\n\n"))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	for _, c := range []struct {
		args []string
		want string
	}{{[]string{"listen"}, "tasks 5.40\n"}, {[]string{"events", "7"}, "{}\n"}} {
		if out, errText, code := run(t, srv, c.args...); code != 0 || out != c.want {
			t.Errorf("moor %v exit %d printed %q (%s), want %q", c.args, code, out, errText, c.want)
		}
	}
}
