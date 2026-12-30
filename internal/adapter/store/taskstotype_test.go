package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// typeRow is one task the sweep's read may name: its machine, state, keep window and, when set, a person's line and
// when it was written against the task's end.
type typeRow struct {
	id      domain.TaskID
	machine domain.RunnerID
	state   domain.State
	keep    time.Duration
	line    time.Duration
	held    bool
}

// The sweep of a machine's link reads, in one statement, the tasks on the machine and the done ones that keep their
// session and were told a held line since they ended. A done task nobody spoke to is not read, so it costs no read of
// its own rows.
func TestTasksToTypeAddsOnlyTheKeptDoneTasksToldALineSinceTheyEnded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := freshStore(t)
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Minute)
	rows := []typeRow{
		{"running", "r1", domain.Running, 0, 0, false},
		{"owed", "r1", domain.Done, time.Hour, 10 * time.Second, true},
		{"quiet", "r1", domain.Done, time.Hour, 0, false},
		{"typed-before-end", "r1", domain.Done, time.Hour, -10 * time.Second, true},
		{"agent-after-end", "r1", domain.Done, time.Hour, 10 * time.Second, false},
		{"window-over", "r1", domain.Done, -time.Second - time.Minute, 10 * time.Second, true},
		{"failed", "r1", domain.Failed, time.Hour, 10 * time.Second, true},
		{"elsewhere", "r2", domain.Done, time.Hour, 10 * time.Second, true},
	}
	for _, r := range rows {
		saveTypeRow(t, s, r, ended)
	}
	got, err := s.TasksToType(ctx, "r1", now, 200)
	if err != nil {
		t.Fatal(err)
	}
	var ids []domain.TaskID
	for _, task := range got {
		ids = append(ids, task.ID)
	}
	if want := []domain.TaskID{"owed", "running"}; !slices.Equal(ids, want) {
		t.Errorf("read %q, want %q", ids, want)
	}
}

func saveTypeRow(t *testing.T, s *Store, r typeRow, ended time.Time) {
	t.Helper()
	task := newTask(string(r.id), domain.Revision(r.id))
	task.State, task.Runner, task.CreatedAt = r.state, r.machine, ended.Add(-time.Hour)
	events := []domain.EventRow{row(task.ID, 1)}
	if r.state != domain.Running {
		task.EndedAt, task.KeepUntil = ended, ended.Add(r.keep)
	}
	if r.line != 0 {
		role := domain.RolePerson
		if !r.held {
			role = domain.RoleAgent
		}
		d := domain.MessageData{Role: role, Text: "also the header", ID: "line-" + string(r.id)}
		if r.held {
			d.Held = domain.HeldScreen
		}
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, domain.EventRow{Task: task.ID, Seq: 2, At: ended.Add(r.line), Kind: domain.KindMessage, Data: data})
	}
	task.LastSeq = int64(len(events))
	if _, err := s.Save(context.Background(), domain.TaskWrite{Task: task, Create: true, Events: events}); err != nil {
		t.Fatal(err)
	}
}
