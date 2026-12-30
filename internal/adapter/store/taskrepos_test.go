package store

import (
	"context"
	"reflect"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestATaskReadsBackTheRepositoriesItWasSavedWithAsTheyWereWritten(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	task := newTask("t1", "r1")
	task.Repo = domain.Repo{Host: "forge", Path: "Acme/Shop"}
	task.Repos = []domain.TaskRepo{{Repo: task.Repo, Actions: []domain.ForgeAction{domain.ForgeRead}}}
	mustCreate(t, s, task)
	got, err := s.Load(context.Background(), task.ID)
	if err != nil || !reflect.DeepEqual(got.Repos, task.Repos) {
		t.Fatalf("loaded %+v, %v, want %+v", got.Repos, err, task.Repos)
	}
}
