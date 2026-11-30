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

// notAllowedPin is a replica whose home's lock pins a skill of a repository the settings do not allow yet.
func notAllowedPin(t *testing.T) (*homeRig, *homeRepo) {
	t.Helper()
	r := newHomeRig(t)
	pinned, err := r.git.Add(sharedPath, homeToken).Commit("main", map[string]string{"lint/SKILL.md": "lint\n"})
	if err != nil {
		t.Fatal(err)
	}
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), skillpack.LockFile: lockOf(pinEntry(sharedPath, pinned, "lint"))})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", idleFetched(h))
	return r, h
}

func idleFetched(h *homeRepo) func() bool {
	return func() bool { _, err := h.SkillsAt(""); return err == nil && idle(h)() }
}

func TestAStartOfATaskWhoseHomePinsASkillNotPlacedIsRefusedWithThePinsLine(t *testing.T) {
	_, h := notAllowedPin(t)
	_, err := setupLines(h)(context.Background(), domain.Task{ID: "t1"})
	var refused *machine.RefusedStart
	if !errors.As(err, &refused) {
		t.Fatalf("the start got %v, want it refused", err)
	}
	if want := sharedPath + " is not in the settings' allowed repositories."; !strings.HasPrefix(refused.Reason, "The pinned skill lint from github.com/"+sharedPath) || !strings.HasSuffix(refused.Reason, want) {
		t.Errorf("reason %q", refused.Reason)
	}
}

func TestARepositoryAllowedAfterTheHomeFetchIsPlacedAtTheNextStartWithoutANewHomeCommit(t *testing.T) {
	r, h := notAllowedPin(t)
	r.mu.Lock()
	r.allow = []domain.Repo{sharedRepo}
	r.mu.Unlock()
	if _, err := setupLines(h)(context.Background(), domain.Task{ID: "t1"}); err != nil {
		t.Fatalf("the start after the save got %v", err)
	}
	if p := skillsNow(h); strings.Join(p.Names, ",") != "lint" || p.Problem != "" {
		t.Errorf("the desk would get %v with problem %q, want the pinned skill", p.Names, p.Problem)
	}
}

func TestAHomeWithNoLockOrAnEmptyOneStartsAsBefore(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no lock":    {"tasks/a.yaml": spec("alpha")},
		"empty lock": {"tasks/a.yaml": spec("alpha"), skillpack.LockFile: ""},
		"no entries": {"tasks/a.yaml": spec("alpha"), skillpack.LockFile: "skills: []\n"},
	} {
		r := newHomeRig(t)
		r.commit("main", files)
		h := r.replica("", time.Hour)
		eventually(t, "the first fetch", idleFetched(h))
		if _, err := setupLines(h)(context.Background(), domain.Task{ID: "t1"}); err != nil {
			t.Errorf("%s: the start got %v", name, err)
		}
	}
}
