package store

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheTextFilterFindsAGitHubAccountByItsLogin(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx := context.Background()
	for i, by := range []domain.Person{"github.com/7", "github.com/8"} {
		task := newTask(string(rune('1'+i)), domain.Revision(by))
		task.StartedBy = by
		if _, err := s.Save(ctx, domain.TaskWrite{Task: task, Create: true, Events: []domain.EventRow{row(task.ID, 1)}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO people (forge_host, forge_user_id, login, name, updated_at)
		VALUES ('github.com', '7', 'Dana', 'D', now()), ('github.com', '8', 'Eli', 'E', now())`); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTasks(ctx, domain.TaskFilter{Text: "dAN"})
	if err != nil || len(got.Items) != 1 || got.Items[0].Task.ID != "1" {
		t.Errorf("a login %+v, %v, want task 1 only", got.Items, err)
	}
}
