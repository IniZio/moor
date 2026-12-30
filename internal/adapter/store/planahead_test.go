package store

import (
	"context"
	"strings"
	"testing"
)

func TestTheRunAheadReadUsesTheKeyIndex(t *testing.T) {
	t.Parallel()
	s := freshStore(t)
	ctx := context.Background()
	_, err := s.pool.Exec(ctx, `INSERT INTO tasks (id, repo_host, repo_path, prompt, state, version, created_at, spec_name, spec_file, event_source, event_group, event_rev)
		SELECT 't' || i, 'h', 'p' || (i % 400), '', CASE WHEN i % 3 = 0 THEN 'running' ELSE 'done' END, 1, now(), 'review', 'specs/review.yaml', 'forge', 'g' || (i / 10), 'r' || i
		FROM generate_series(1, 20000) AS i`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "ANALYZE tasks"); err != nil {
		t.Fatal(err)
	}
	plan := planOf(t, s, selectLiveOf, "h", "p3", "review", liveStates())
	t.Logf("plan:\n%s", plan)
	if !strings.Contains(plan, "tasks_event_key") {
		t.Errorf("the run ahead read does not use tasks_event_key:\n%s", plan)
	}
}
