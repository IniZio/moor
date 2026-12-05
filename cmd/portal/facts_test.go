package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/domain"
)

const factsFile = "repos/github.com/example-org/shop-web/seed-data/SKILL.md"

// factsHome is a home whose repository skill holds a bare fact and two workarounds, one on an issue that is closed.
func factsHome(t *testing.T) (*homeRepo, *homeRig, *issueStates) {
	t.Helper()
	r := newHomeRig(t)
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), factsFile: "# Seed data\n" +
		"- The teacher login is t1@example.com. <!-- from: task/41, kind: repo -->\n" +
		"- Nobody said where this came from.\n" +
		"- Install with npm ci. <!-- from: task/42, kind: workaround https://github.com/example-org/moor/issues/7 -->\n" +
		"- Use the mirror. <!-- from: task/43, kind: workaround https://github.com/example-org/moor/issues/8 -->\n" +
		"- Skip the e2e on arm. <!-- from: task/44, kind: workaround https://github.com/example-org/moor/issues/9 -->\n"})
	states := &issueStates{closed: map[string]bool{"https://github.com/example-org/moor/issues/7": true, "https://github.com/example-org/moor/issues/8": false}}
	h := &homeRepo{repo: homeRepoName, gitBase: r.git.URL(), token: r.token, fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: silentLog(), issueClosed: states.read, lintBase: (&lintBases{}).keep}
	h.start(context.Background(), time.Hour)
	t.Cleanup(h.close)
	eventually(t, "the first lint", func() bool { return len(factProblems(t, h)) > 0 })
	eventually(t, "the worker to rest", idle(h))
	return h, r, states
}

type lintBases struct {
	mu   sync.Mutex
	kept map[domain.Repo]domain.Commit
}

func (b *lintBases) keep(_ context.Context, home domain.Repo, commit domain.Commit) (domain.Commit, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.kept == nil {
		b.kept = map[domain.Repo]domain.Commit{}
	}
	if _, ok := b.kept[home]; !ok {
		b.kept[home] = commit
	}
	return b.kept[home], nil
}

type issueStates struct {
	mu     sync.Mutex
	closed map[string]bool
	reads  int
}

func (s *issueStates) read(_ context.Context, link string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	closed, ok := s.closed[link]
	if !ok {
		return false, errors.New("404 Not Found")
	}
	return closed, nil
}

func factProblems(t *testing.T, h *homeRepo) []string {
	t.Helper()
	files, err := h.TaskSpecs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if f.File == factsFile {
			out = append(out, f.Problem)
		}
	}
	return out
}

func TestTheHomeLintNamesAClosedWorkaroundAndAnUnreadableIssueButNoFactFromBeforeItsFirstLint(t *testing.T) {
	t.Parallel()
	h, _, _ := factsHome(t)
	got := factProblems(t, h)
	if len(got) != 1 {
		t.Fatalf("problems %q, want one entry for the file", got)
	}
	for _, w := range []string{"Line 4: the issue of this workaround, https://github.com/example-org/moor/issues/7, is closed", "Line 6: the issue of this workaround, https://github.com/example-org/moor/issues/9, could not be read: 404"} {
		if !strings.Contains(got[0], w) {
			t.Errorf("the problem %q lacks %q", got[0], w)
		}
	}
	if strings.Contains(got[0], "issues/8") || strings.Contains(got[0], "Facts on") {
		t.Errorf("an open issue's workaround or a fact from before the first lint is named: %q", got[0])
	}
}

func TestTheHomeLintNamesFactsAddedOrChangedAfterItsFirstLint(t *testing.T) {
	t.Parallel()
	h, r, _ := factsHome(t)
	r.commit("main", map[string]string{factsFile: "# Seed data\n" +
		"- A new fact with no source.\n" +
		"- The teacher login is t1@example.com. <!-- from: task/41, kind: repo -->\n" +
		"- Nobody said where this came from.\n" +
		"- Install with npm ci. <!-- from: task/42, kind: workaround https://github.com/example-org/moor/issues/7 -->\n" +
		"- Use the mirror, edited. <!-- from: task/43 -->\n"})
	h.Pushed(homeRepoName, "main")
	eventually(t, "the new facts to show", func() bool {
		return slices.ContainsFunc(factProblems(t, h), func(p string) bool { return strings.Contains(p, "Facts on lines 2, 6 say") })
	})
	if got := factProblems(t, h); len(got) != 1 || !strings.Contains(got[0], "Line 5: the issue of this workaround, https://github.com/example-org/moor/issues/7, is closed") {
		t.Fatalf("problems %q, want the closed workaround still named", got)
	}
}

func TestTheHomeLintReadsTheIssuesAgainOnlyOnANewCommitOrOnceTheLintIsOld(t *testing.T) {
	t.Parallel()
	h, _, states := factsHome(t)
	reads := func() int { states.mu.Lock(); defer states.mu.Unlock(); return states.reads }
	before := reads()
	h.Pushed(homeRepoName, "main")
	eventually(t, "the refetch", idle(h))
	if n := reads(); n != before {
		t.Fatalf("a refetch of the same commit read %d issues", n-before)
	}
	states.mu.Lock()
	states.closed["https://github.com/example-org/moor/issues/8"] = true
	states.mu.Unlock()
	h.mu.Lock()
	h.linted = time.Now().Add(-lintEvery)
	h.mu.Unlock()
	h.Pushed(homeRepoName, "main")
	eventually(t, "the second workaround to show as ended", func() bool {
		return slices.ContainsFunc(factProblems(t, h), func(p string) bool { return strings.Contains(p, "issues/8, is closed") })
	})
}
