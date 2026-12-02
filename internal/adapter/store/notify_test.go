package store

import (
	"bytes"
	"context"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestLevelsKeepOnlyWhatDiffersFromTheDefault(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	scope := domain.SpecScope("pr-evidence")
	for _, l := range []domain.Level{domain.WatchAll, domain.Ignore, domain.Participating} {
		if err := s.SetNotifyLevel(ctx, "Mia", scope, l); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.NotifyLevels(ctx); err != nil || len(got) != 0 {
		t.Fatalf("levels %v, %v, want none after the default was set", got, err)
	}
	if err := s.SetNotifyLevel(ctx, "Mia", scope, domain.WatchAll); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.NotifyLevels(ctx); got["Mia"][scope] != domain.WatchAll {
		t.Fatalf("levels %v", got)
	}
}

func TestEachNewAskAndEndedTaskIsClaimedOnce(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	task := mustCreate(t, s, newTask("t1", "r1"))
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 0 {
		t.Fatalf("claimed %v, %v before anything happened", n, err)
	}
	if _, err := s.AddAsk(ctx, domain.Ask{Task: task.ID, Key: "k1", Kind: domain.AskQuestion, Text: "Which?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, "UPDATE tasks SET state = 'done' WHERE id = $1", string(task.ID)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 2 || n[0].Ask == nil || n[1].Task != task.ID {
		t.Fatalf("claimed %+v, %v, want the ask and the ended task", n, err)
	}
	if n, err := s.ClaimNotices(ctx); err != nil || len(n) != 0 {
		t.Fatalf("claimed %+v, %v again", n, err)
	}
}

// flipBox stands in for the secret box: it hides the value by inverting its bytes.
type flipBox struct{}

func flip(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = ^c
	}
	return out
}

func (flipBox) Seal(plain []byte) ([]byte, string, error)    { return flip(plain), "k", nil }
func (flipBox) Open(sealed []byte, _ string) ([]byte, error) { return flip(sealed), nil }

func assertSealedPushKey(t *testing.T, s *Store) {
	t.Helper()
	var stored []byte
	if err := s.db.QueryRow(context.Background(), "SELECT private_key FROM web_push_key").Scan(&stored); err != nil || bytes.Contains(stored, []byte("priv")) {
		t.Fatalf("stored %q, %v, want it sealed", stored, err)
	}
}

func TestThePushKeyIsMadeOnceAndSharedAndPushersAreTheOnesWithPush(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	made := 0
	mint := func() (string, string, error) { made++; return "pub", "priv", nil }
	for range 2 {
		if pub, priv, err := s.PushKey(ctx, flipBox{}, mint); err != nil || pub != "pub" || priv != "priv" {
			t.Fatalf("key %q %q, %v", pub, priv, err)
		}
	}
	assertSealedPushKey(t, s)
	if made != 1 {
		t.Fatalf("made the key %d times", made)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO people (forge_host, forge_user_id, login, name, updated_at) VALUES ('github.com', '1', 'a', 'A', now()), ('github.com', '2', 'b', 'B', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO person_repositories (forge_host, forge_user_id, repositories, fetched_at)
		VALUES ('github.com', '1', '[{"repo":"github.com/o/r","push":true}]', now()), ('github.com', '2', '[{"repo":"github.com/o/r","push":false}]', now())`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PushPeople(ctx, domain.Repo{Host: "github.com", Path: "o/r"}); err != nil || len(got) != 1 || got[0] != "github.com/1" {
		t.Fatalf("pushers %v, %v", got, err)
	}
}
