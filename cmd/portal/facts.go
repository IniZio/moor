package main

import (
	"context"
	"fmt"
	"io/fs"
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
	var out []domain.SpecFile
	before, err := h.factsBefore(ctx, snap)
	if err != nil {
		out = append(out, domain.SpecFile{File: skillpack.ReposDir, Problem: "New facts are not linted for now: " + err.Error() + "."})
		before = snap.Files
	}
	facts, err := skillpack.ReadFacts(snap.Files, before)
	if err != nil {
		return append(out, domain.SpecFile{File: skillpack.ReposDir, Problem: err.Error()})
	}
	add := func(file, problem string) {
		if n := len(out); n > 0 && out[n-1].File == file {
			out[n-1].Problem += " " + problem
			return
		}
		out = append(out, domain.SpecFile{File: file, Problem: problem, Commit: domain.Commit(snap.Commit)})
	}
	for _, p := range append(facts.Problems, h.endedWorkarounds(ctx, facts.Workarounds)...) {
		add(p.File, p.Text)
	}
	return out
}

// endedWorkarounds reads each workaround's issue once and names those that ended or cannot be read.
func (h *homeRepo) endedWorkarounds(ctx context.Context, workarounds []skillpack.Fact) []skillpack.FactProblem {
	var out []skillpack.FactProblem
	closed := map[string]error{}
	for _, f := range workarounds {
		why, seen := closed[f.Issue]
		if !seen {
			why = h.workaroundEnded(ctx, f.Issue)
			closed[f.Issue] = why
		}
		if why != nil {
			out = append(out, skillpack.FactProblem{File: f.File, Text: fmt.Sprintf("Line %d: %v.", f.Line, why)})
		}
	}
	return out
}

// factsBefore is the home at its first fact lint, whose lines are never flagged; nil, with no record, lints them all.
func (h *homeRepo) factsBefore(ctx context.Context, snap githome.Snapshot) (fs.FS, error) {
	if h.lintBase == nil {
		return nil, nil
	}
	base, err := h.lintBase(ctx, h.repo, domain.Commit(snap.Commit))
	switch {
	case err != nil:
		return nil, err
	case string(base) == snap.Commit:
		return snap.Files, nil
	case h.base.Commit == string(base):
		return h.base.Files, nil
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	token, err := h.token(ctx, h.repo)
	if err != nil {
		return nil, err
	}
	old, err := h.fetch(ctx, githome.Remote{URL: h.url(h.repo), Commit: string(base), Token: token})
	if err != nil {
		return nil, fmt.Errorf("the home at %s, its first fact lint, could not be fetched: %s", base.Short(), strings.ReplaceAll(err.Error(), token, "***"))
	}
	h.base = old
	return old.Files, nil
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
