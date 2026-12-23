package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func createTask(t *testing.T, s *Store, id string) {
	t.Helper()
	w := domain.TaskWrite{Task: newTask(id, "r"+domain.Revision(id)), Create: true, Events: []domain.EventRow{{Task: domain.TaskID(id), Seq: 1, At: time.Unix(1, 0), Kind: domain.KindNote}}}
	if _, err := s.Save(context.Background(), w); err != nil {
		t.Fatal(err)
	}
}
