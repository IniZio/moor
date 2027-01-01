package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

// A comment line never reaches an EventSource listener, so the page could not tell a quiet stream from a dead one.
func TestAQuietListStreamSaysItIsAliveAsANamedEvent(t *testing.T) {
	t.Parallel()
	w, r := httptest.NewRecorder(), httptest.NewRequest("GET", "/api/tasks/events", nil)
	sess, err := openStream(w, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&stampFeed{sess: sess}).idle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := w.Body.String(); !strings.Contains(got, "event: alive\ndata: ") {
		t.Errorf("a quiet stream wrote %q, want an alive event", got)
	}
}
