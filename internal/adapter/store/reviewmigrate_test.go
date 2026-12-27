package store

import (
	"context"
	"database/sql"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A task whose first version waits for its review on a database from before the review column keeps waiting, at the
// step its notes reached, and no other task waits.
func TestTheReviewColumnKeepsTheWaitOfATaskFromBeforeIt(t *testing.T) {
	ctx := context.Background()
	db, up := migratedTo(t, 92)
	const task = "INSERT INTO tasks (id, repo_host, repo_path, prompt, review_prompt, state, version, created_at) VALUES ($1, 'forge.example', 'acme/shop', 'p', $2, $3, 1, now())"
	const version = "INSERT INTO result_versions (task_id, version, entry_url, line, digest, published_at, output) VALUES ($1, $2, 'https://pages.example', 'it works', $3, now(), $4)"
	const note = "INSERT INTO task_events (task_id, seq, at, kind, data) VALUES ($1, $2, now(), 'note', json_build_object('text', $3::text))"
	rows := []struct {
		id, review, state string
		outputs           []string
		notes             []string
	}{
		{"owed", "check it", "running", []string{""}, nil},
		{"typed", "check it", "running", []string{""}, []string{"review sent"}},
		{"taken", "check it", "waiting", []string{"", "extra"}, []string{"review sent", "review started"}},
		{"second", "check it", "running", []string{"", ""}, []string{"review sent"}},
		{"done", "check it", "done", []string{""}, []string{"review sent"}},
		{"none", "check it", "running", nil, nil},
		{"plain", "", "running", []string{""}, nil},
	}
	for _, r := range rows {
		mustExec(t, db, task, r.id, r.review, r.state)
		for i, out := range r.outputs {
			mustExec(t, db, version, r.id, i+1, r.id+string(rune('a'+i)), out)
		}
		for i, text := range r.notes {
			mustExec(t, db, note, r.id, i+1, text)
		}
	}
	if _, err := up.Up(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"owed": "owed", "typed": "typed", "taken": "taken", "second": "", "done": "", "none": "", "plain": ""}
	for id, w := range want {
		var got string
		if err := db.QueryRowContext(ctx, "SELECT review FROM tasks WHERE id = $1", id).Scan(&got); err != nil || got != w {
			t.Errorf("the review of %s is %q, %v; want %q", id, got, err, w)
		}
	}
}

func TestATaskKeepsItsReviewStep(t *testing.T) {
	s := freshStore(t)
	made := newTask("t1", "r1")
	made.Review = domain.ReviewTaken
	mustCreate(t, s, made)
	if got, err := s.Load(context.Background(), "t1"); err != nil || got.Review != domain.ReviewTaken {
		t.Fatalf("loaded review %q, %v; want taken", got.Review, err)
	}
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}
