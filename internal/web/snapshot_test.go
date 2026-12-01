package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// laterWrite is a task whose next write commits between the snapshot's read of the task and of its rows.
type laterWrite struct{ oneTask }

func (laterWrite) EventsAfter(_ context.Context, id domain.TaskID, after int64, _ int) ([]domain.EventRow, error) {
	var out []domain.EventRow
	for seq := after + 1; seq <= 3; seq++ {
		out = append(out, domain.EventRow{Task: id, Seq: seq, Kind: domain.KindNote, Data: []byte(`{"text":"n"}`)})
	}
	return out, nil
}

func (laterWrite) NewestNote(context.Context, domain.TaskID, string) (domain.EventRow, bool, error) {
	return domain.EventRow{}, false, nil
}

func (laterWrite) Versions(context.Context, domain.TaskID) ([]domain.ResultVersion, error) {
	return nil, nil
}

func TestATaskSnapshotShowsTheRowsOfTheTaskItShowsAndNoLaterOnes(t *testing.T) {
	task := domain.Task{ID: "7", State: domain.Running, LastSeq: 2}
	h, err := New(Config{UserHeader: "X-User"}, Deps{Terms: sessionless{}, Tasks: laterWrite{oneTask{t: task}}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/tasks/7", nil)
	r.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var snap struct {
		Events  []struct{ Seq int64 } `json:"events"`
		LastSeq int64                 `json:"last_seq"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil || w.Code != http.StatusOK {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	if len(snap.Events) != 2 || snap.LastSeq != 2 {
		t.Errorf("the snapshot of a task at seq 2 shows %d rows up to seq %d, want 2 up to 2", len(snap.Events), snap.LastSeq)
	}
}
