package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheHeldBoxPageSaysWhatHappenedNewestFirst(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	box := domain.Box{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, SleepAfter: time.Hour, CreatedAt: at}
	page := func(notes map[string]domain.BoxNote) string {
		box.Notes = notes
		r := httptest.NewRequest(http.MethodGet, "/boxes/api", nil)
		r.Header.Set("X-User", "kai@example.com")
		w := httptest.NewRecorder()
		heldServer(t, &heldKeeper{boxes: []domain.Box{box}}).ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("the page answered %d", w.Code)
		}
		return w.Body.String()
	}
	if got := page(nil); strings.Contains(got, "What happened") {
		t.Error("the page of a Box nothing happened to has a What happened table")
	}
	got := page(map[string]domain.BoxNote{
		domain.PhaseDisk:        {Detail: domain.DiskGrew(20 << 30), At: at.Add(time.Minute)},
		domain.PhaseMoved:       {Detail: domain.MovedDetail(true, ""), At: at.Add(3 * time.Minute)},
		domain.PhaseOutOfMemory: {Detail: "Box main command 4 stopped for memory; commands in this Box may use 768 MiB", At: at.Add(2 * time.Minute)},
	})
	for _, want := range []string{
		"What happened",
		"Moved to another node; processes kept.", "Jan 2, 09:03",
		"Out of memory: Box main command 4 stopped for memory; commands in this Box may use 768 MiB.", "Jan 2, 09:02",
		"Disk grew to 20 GiB.", "Jan 2, 09:01",
	} {
		_, rest, ok := strings.Cut(got, want)
		if !ok {
			t.Fatalf("the page lacks %q, or has it out of order", want)
		}
		got = rest
	}
}
