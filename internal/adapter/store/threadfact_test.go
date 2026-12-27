package store

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// A thread's stored fact, that it owns no repository of its own, reads back with its repositories, and an ordinary task
// reads back without it. A portal of an earlier release, which reads the repos column as a list alone, refuses the
// thread's row and still reads the ordinary one, so during a rollout it serves the thread nothing of the home.
func TestAThreadsStoredFactReadsBackAndAnEarlierReleaseRefusesItsRow(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	for _, want := range []domain.Task{savedOnHome(t, s, "1", true), savedOnHome(t, s, "2", false)} {
		got, err := s.Load(context.Background(), want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.OwnsNoRepo != want.OwnsNoRepo || !reflect.DeepEqual(got.Repos, want.Repos) {
			t.Errorf("task %s read back owning none %v with %+v, want %v with %+v", want.ID, got.OwnsNoRepo, got.Repos, want.OwnsNoRepo, want.Repos)
		}
		if raw, refused := earlierReleaseRead(t, s, want.ID); refused != want.OwnsNoRepo {
			t.Errorf("task %s: an earlier release refuses the row %v, want %v (%s)", want.ID, refused, want.OwnsNoRepo, raw)
		}
	}
}

// savedOnHome stores a queued task on the home with read there and on shop-web, owning no repository of its own when owns.
func savedOnHome(t *testing.T, s *Store, id domain.TaskID, owns bool) domain.Task {
	t.Helper()
	home := domain.Repo{Host: "github.com", Path: "acme/home"}
	web := domain.Repo{Host: "github.com", Path: "acme/shop-web"}
	read := []domain.ForgeAction{domain.ForgeRead}
	tk := domain.Task{
		ID: id, Repo: home, Prompt: "look", StartedBy: "kai@example.com", State: domain.Queued, OwnsNoRepo: owns,
		Repos: []domain.TaskRepo{{Repo: home, Actions: read}, {Repo: web, Actions: read}}, CreatedAt: time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC),
	}
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: tk, Create: true}); err != nil {
		t.Fatal(err)
	}
	return tk
}

// earlierReleaseRead reads the task's repos column as a portal of an earlier release does, a list alone, and tells
// whether that read refuses it.
func earlierReleaseRead(t *testing.T, s *Store, id domain.TaskID) ([]byte, bool) {
	t.Helper()
	var raw []byte
	if err := s.db.QueryRow(context.Background(), "SELECT repos FROM tasks WHERE id = $1", string(id)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var earlier []rowRepo
	return raw, json.Unmarshal(raw, &earlier) != nil
}
