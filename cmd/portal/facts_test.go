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
)

const factsFile = "repos/github.com/example-org/shop-web/seed-data/SKILL.md"

// factsHome is a home whose repository skill holds a bare fact and two workarounds, one on an issue that is closed.
func factsHome(t *testing.T) (*homeRepo, *homeRig, *issueStates) {
	t.Helper()
	r := newHomeRig(t)
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), factsFile: "# Seed data\n" +
		"- The teacher login is t1@example.com. <!-- from: task/41, kind: repo -->\n" +
		"- Nobody said where this came from.\n" +
		"- Install with npm ci. <!-- kind: workaround https://github.com/example-org/moor/issues/7 -->\n" +
		"- Use the mirror. <!-- from: task/43, kind: workaround https://github.com/example-org/moor/issues/8 -->\n" +
		"- Skip the e2e on arm. <!-- from: task/44, kind: workaround https://github.com/example-org/moor/issues/9 -->\n"})
	states := &issueStates{closed: map[string]bool{"https://github.com/example-org/moor/issues/7": true, "https://github.com/example-org/moor/issues/8": false}}
	h := &homeRepo{repo: homeRepoName, gitBase: r.git.URL(), token: r.token, fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: silentLog(), issueClosed: states.read}
	h.start(context.Background(), time.Hour)
	t.Cleanup(h.close)
	eventually(t, "the first lint", func() bool { return len(factProblems(t, h)) > 0 })
	eventually(t, "the worker to rest", idle(h))
	return h, r, states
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

func TestTheHomeLintNamesAClosedWorkaroundAndAnUnreadableIssueWithOrWithoutATaskButNoBareFact(t *testing.T) {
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
		t.Errorf("an open issue's workaround or a bare fact is named: %q", got[0])
	}
}

func TestTheHomeLintNamesNothingForAWorkaroundWhoseIssueIsOpen(t *testing.T) {
	t.Parallel()
	r := newHomeRig(t)
	r.commit("main", map[string]string{"tasks/a.yaml": spec("alpha"), factsFile: "# Seed data\n" +
		"- Nobody said where this came from.\n" +
		"- Use the mirror. <!-- kind: workaround https://github.com/example-org/moor/issues/8 -->\n"})
	states := &issueStates{closed: map[string]bool{"https://github.com/example-org/moor/issues/8": false}}
	h := &homeRepo{repo: homeRepoName, gitBase: r.git.URL(), token: r.token, fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: silentLog(), issueClosed: states.read}
	h.start(context.Background(), time.Hour)
	t.Cleanup(h.close)
	eventually(t, "the issue to be read", func() bool { states.mu.Lock(); defer states.mu.Unlock(); return states.reads > 0 })
	eventually(t, "the worker to rest", idle(h))
	if got := factProblems(t, h); len(got) != 0 {
		t.Fatalf("problems %q, want none", got)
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
