package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A task's Box rows are the rows that say where its Boxes are, and the notes that start that fold afresh: nothing else of
// its history comes with them.
func TestBoxRowsAreTheBoxesAndTheReopensAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	row := func(seq int64, kind domain.EventKind, data string) domain.EventRow {
		return domain.EventRow{Task: "1", Seq: seq, At: time.Unix(seq, 0), Kind: kind, Data: json.RawMessage(data)}
	}
	rows := []domain.EventRow{
		row(1, domain.KindNote, `{"text":"setup: done"}`),
		row(2, domain.KindBox, `{"state":"ready"}`),
		row(3, domain.KindNote, `{"text":"reopened: kai@example.com"}`),
		row(4, domain.KindNote, `{"text":"reopened later: not a phase"}`),
		row(5, domain.KindBox, `{"state":"starting"}`),
	}
	task := newTask("1", "r1")
	task.LastSeq = int64(len(rows))
	if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: rows}); err != nil {
		t.Fatal(err)
	}
	got, err := s.BoxRows(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for _, r := range got {
		seqs = append(seqs, r.Seq)
	}
	if want := []int64{2, 3, 5}; !slices.Equal(seqs, want) {
		t.Errorf("Box rows at seq %v, want %v", seqs, want)
	}
}
