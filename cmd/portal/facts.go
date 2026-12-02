package main

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/domain"
)

// lintEvery is how often the facts are linted again with no new home commit, so a workaround whose issue closed shows.
const lintEvery = time.Hour

// lintDue says whether the facts of a fetched commit are linted now: a new commit, or the last lint is old.
func (h *homeRepo) lintDue(moved bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.issueClosed != nil && (moved || time.Since(h.linted) >= lintEvery)
}

// lintFacts reads the facts of the home's repository folders and says what is wrong with them: a fact that names
// neither its task nor its kind, and a workaround whose issue is closed or cannot be read.
func (h *homeRepo) lintFacts(ctx context.Context, snap githome.Snapshot) []domain.SpecFile {
	facts, err := skillpack.ReadFacts(snap.Files)
	if err != nil {
		return []domain.SpecFile{{File: skillpack.ReposDir, Problem: err.Error()}}
	}
	out := make([]domain.SpecFile, 0, len(facts.Problems))
	for _, p := range facts.Problems {
		out = append(out, domain.SpecFile{File: p.File, Problem: p.Text, Commit: domain.Commit(snap.Commit)})
	}
	closed := map[string]error{}
	for _, f := range facts.Workarounds {
		why, seen := closed[f.Issue]
		if !seen {
			why = h.workaroundEnded(ctx, f.Issue)
			closed[f.Issue] = why
		}
		if why != nil {
			out = append(out, domain.SpecFile{File: f.File, Problem: fmt.Sprintf("Line %d: %v.", f.Line, why), Commit: domain.Commit(snap.Commit)})
		}
	}
	return out
}

// workaroundEnded is why a workaround is a problem: its issue closed, or its state could not be read. It is nil while
// the issue stays open.
func (h *homeRepo) workaroundEnded(ctx context.Context, link string) error {
	closed, err := h.issueClosed(ctx, link)
	switch {
	case err != nil:
		return fmt.Errorf("the issue of this workaround, %s, could not be read: %w", link, err)
	case closed:
		return fmt.Errorf("the issue of this workaround, %s, is closed: delete the workaround, or name the issue that still needs it", link)
	}
	return nil
}

// IssueClosed reads whether the issue a link names on GitHub is closed.
func (g *githubApp) IssueClosed(ctx context.Context, link string) (bool, error) {
	u, err := url.Parse(link)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if err != nil || u.Host != string(domain.DefaultRepoHost) || len(parts) != 4 || parts[2] != "issues" {
		return false, fmt.Errorf("only an issue on %s is read", domain.DefaultRepoHost)
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil {
		return false, fmt.Errorf("%q is not an issue number", parts[3])
	}
	a, err := g.adapter(ctx)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	return a.IssueClosed(ctx, parts[0]+"/"+parts[1], n) //nolint:wrapcheck // the adapter names the issue
}
