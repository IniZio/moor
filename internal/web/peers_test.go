package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An answer sent to a replica of an older build still reaches the agent: that replica has no type hop and answers it
// 404, so the line goes through its input hop, once.
func TestAnAnswerSentToAReplicaOfAnOlderBuildStillReachesTheAgent(t *testing.T) {
	t.Parallel()
	inputs := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/terminal/7/input", func(w http.ResponseWriter, _ *http.Request) {
		inputs++
		w.WriteHeader(http.StatusNoContent)
	})
	older := httptest.NewServer(mux)
	t.Cleanup(older.Close)
	if _, err := (peers{secret: "s"}).TypeAt(context.Background(), older.URL, "7", "Mia", "[answer 1] howdy"); err != nil || inputs != 1 {
		t.Errorf("typed %d times, err %v; want once, no error", inputs, err)
	}
	mux.HandleFunc("POST /internal/terminal/8/type", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(typeHopHeader, "1")
		http.NotFound(w, r)
	})
	if _, err := (peers{secret: "s"}).TypeAt(context.Background(), older.URL, "8", "Mia", "[answer 1] howdy"); err == nil || inputs != 1 {
		t.Errorf("a terminal the replica does not know: typed %d times, err %v; want a failure, no input", inputs, err)
	}
}
