package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/machine"
)

// unfetchablePin is a replica whose home's lock pins a commit its skill source does not have.
func unfetchablePin(t *testing.T) *homeRepo {
	t.Helper()
	r := newHomeRig(t)
	if _, err := r.git.Add(sharedPath, homeToken).Commit("main", map[string]string{"lint/SKILL.md": "lint\n"}); err != nil {
		t.Fatal(err)
	}
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), skillpack.LockFile: lockOf(pinEntry(sharedPath, strings.Repeat("f", 40), "lint"))})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", idleFetched(h))
	return h
}

func noSpec(context.Context, domain.Task) (domain.RepoSpec, error) { return domain.RepoSpec{}, nil }

func idleFetched(h *homeRepo) func() bool {
	return func() bool { _, err := h.SkillsAt(context.Background(), ""); return err == nil && idle(h)() }
}

func TestAStartOfATaskWhoseHomePinsASkillNotPlacedIsRefusedWithThePinsLine(t *testing.T) {
	t.Parallel()
	h := unfetchablePin(t)
	_, err := setupLines(h, noSpec)(context.Background(), domain.Task{ID: "t1"})
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) {
		t.Fatalf("the start got %v, want it refused", err)
	}
	if want := "is not placed: it could not be fetched"; !strings.HasPrefix(refused.Reason, "The pinned skill lint from github.com/"+sharedPath) || !strings.Contains(refused.Reason, want) {
		t.Errorf("reason %q", refused.Reason)
	}
}

func TestAStartWithNoBoxOfATaskWhoseHomePinsASkillNotPlacedIsRefusedBeforeItsAgentRuns(t *testing.T) {
	t.Parallel()
	reads := newReadSets(stubForge{heads: map[domain.Repo]domain.Commit{shopWeb: "c1"}, modules: map[domain.Commit]string{"c1": ""}}, nil, nil)
	err := admitStart(reads, unfetchablePin(t))(context.Background(), domain.Task{ID: "t1", Repo: shopWeb})
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) || !strings.HasPrefix(refused.Reason, "The pinned skill lint from github.com/"+sharedPath) {
		t.Fatalf("the start got %v, want it refused with the pin's line", err)
	}
	if err := admitStart(reads, noSpecs{})(context.Background(), domain.Task{ID: "t1", Repo: shopWeb}); err != nil {
		t.Fatalf("a home with no pins refused the start: %v", err)
	}
}

func TestAHomeWithNoLockOrAnEmptyOneStartsAsBefore(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"no lock":    {"tasks/a.yaml": spec("alpha")},
		"empty lock": {"tasks/a.yaml": spec("alpha"), skillpack.LockFile: ""},
		"no entries": {"tasks/a.yaml": spec("alpha"), skillpack.LockFile: "skills: []\n"},
	} {
		r := newHomeRig(t)
		r.commit("main", files)
		h := r.replica("", time.Hour)
		eventually(t, "the first fetch", idleFetched(h))
		if _, err := setupLines(h, noSpec)(context.Background(), domain.Task{ID: "t1"}); err != nil {
			t.Errorf("%s: the start got %v", name, err)
		}
	}
}
