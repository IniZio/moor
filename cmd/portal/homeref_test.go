package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func TestASpecReadAtAHomeBranchCarriesThatCommitAndItsSkillsWhileTheNewestStaysCurrent(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	skill := "repos/github.com/example-org/shop-web/quick-check/SKILL.md"
	base := r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), skill: "# quick check\n"})
	cand := r.commit("drop-skill", map[string]string{"tasks/a.yaml": spec("alpha")})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSpecs(t, h, "alpha"))

	files, err := h.TaskSpecsAt(context.Background(), "drop-skill")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Commit != domain.Commit(cand) {
		t.Fatalf("specs at the branch %+v, want alpha at %s", files, cand)
	}
	if got := placedAt(t, h, domain.Commit(cand)); len(got) != 0 {
		t.Errorf("the branch's task gets %v, want no repository skill", got)
	}
	if got := placedAt(t, h, domain.Commit(base)); len(got) != 1 || got[0] != "quick-check" {
		t.Errorf("the base task gets %v, want quick-check", got)
	}
	if set, _ := h.SkillsAt(context.Background(), ""); set.Commit != domain.Commit(base) {
		t.Errorf("a task with no home commit gets %s, want the newest %s", set.Commit, base)
	}
	if _, err := h.TaskSpecsAt(context.Background(), "no-such-branch"); err == nil {
		t.Error("a branch the home lacks gave specs")
	}
}

func TestATaskLockedToAHomeCommitPastTheKeptOnesGetsExactlyThatCommitAndAnUnknownOneIsRefused(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	skill := "repos/github.com/example-org/shop-web/quick-check/SKILL.md"
	old := r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), skill: "# quick check\n"})
	h := r.replica("", time.Hour)
	eventually(t, "the first fetch", hasSpecs(t, h, "alpha"))
	for i := range keptHomes + 1 {
		newest := r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), "tasks/b.yaml": spec("beta" + strconv.Itoa(i))})
		if err := h.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if set, _ := h.SkillsAt(context.Background(), ""); set.Commit != domain.Commit(newest) {
			t.Fatalf("the newest is %s, want %s", set.Commit, newest)
		}
	}
	if got := placedAt(t, h, domain.Commit(old)); len(got) != 1 || got[0] != "quick-check" {
		t.Errorf("the locked task gets %v, want quick-check of its own commit", got)
	}
	_, err := h.SkillsAt(context.Background(), domain.Commit(strings.Repeat("ab", 20)))
	var gone *unreachableHome
	if !errors.As(err, &gone) {
		t.Errorf("an unknown commit gave %v, want it refused as unreachable", err)
	}
}

func placedAt(t *testing.T, h *homeRepo, commit domain.Commit) []string {
	t.Helper()
	set, err := h.SkillsAt(context.Background(), commit)
	if err != nil || set.Commit != commit {
		t.Fatalf("skills at %q: %+v %v", commit, set, err)
	}
	return set.Pack.PlacedFor("github.com", "example-org/shop-web").Repository
}
