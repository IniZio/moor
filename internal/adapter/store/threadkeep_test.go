package store

import (
	"context"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// keepPrompt stores a plain prompt by kai on the home, running, made at minute.
func keepPrompt(t *testing.T, s *Store, id domain.TaskID, minute int) domain.Task {
	t.Helper()
	tk := domain.Task{
		ID: id, Repo: domain.Repo{Host: "github.com", Path: "acme/home"}, Prompt: "look", StartedBy: "kai@example.com", State: domain.Running,
		CreatedAt: time.Date(2026, 12, 27, 9, minute, 0, 0, time.UTC),
	}
	got, err := s.Save(context.Background(), domain.TaskWrite{Task: tk, Create: true})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// inThread makes tk the task of a Slack thread of its own.
func inThread(t *testing.T, s *Store, tk domain.Task) {
	t.Helper()
	ctx := context.Background()
	k := domain.ThreadKey{Surface: "slack", Ref: "T/C/" + string(tk.ID)}
	if opened, err := s.OpenThread(ctx, k, domain.Thread{StartedBy: tk.StartedBy, Line: &domain.MessageData{Text: "look"}}, tk.CreatedAt); err != nil || !opened {
		t.Fatalf("open thread: %v %v", opened, err)
	}
	if took, err := s.StartThread(ctx, k, tk.ID); err != nil || !took {
		t.Fatalf("start thread: %v %v", took, err)
	}
}

func hasNewer(t *testing.T, s *Store, tk domain.Task) bool {
	t.Helper()
	newer, err := s.HasNewer(context.Background(), tk)
	if err != nil {
		t.Fatal(err)
	}
	return newer
}

// Two threads by one person on the home are two pieces of work: the newer leaves the older its keep. Two plain prompts
// by one person on one repository with no thread are one piece of work as before, and a thread's task neither cuts nor
// is cut by them.
func TestTwoThreadsByOnePersonDoNotCutEachOthersKeep(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	older, newer := keepPrompt(t, s, "1", 0), keepPrompt(t, s, "2", 1)
	inThread(t, s, older)
	inThread(t, s, newer)
	if hasNewer(t, s, older) {
		t.Error("the older thread's task has a newer run of its work, want none: another thread is other work")
	}
	plainOld, plainNew := keepPrompt(t, s, "3", 2), keepPrompt(t, s, "4", 3)
	if !hasNewer(t, s, plainOld) || hasNewer(t, s, plainNew) {
		t.Error("two plain prompts with no thread: want the older cut by the newer, as before")
	}
	if hasNewer(t, s, newer) {
		t.Error("a thread's task is cut by later plain prompts, want its own work")
	}
}
