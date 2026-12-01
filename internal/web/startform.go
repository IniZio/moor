package web

import (
	"context"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// repoMenu is the repositories a task box offers and those the filter offers, with the lines about the lists when they
// are stale or missing.
type repoMenu struct {
	Repos []domain.Repo
	Seen  []domain.Repo
	Note  string
	sight domain.Sight
}

// locked is the line in place of Start for a person who sees want (or any repository) but may start on none.
func (m repoMenu) locked(want []domain.Repo) string {
	line := ""
	for _, r := range m.Seen {
		switch why := m.sight.Refusal(r); {
		case len(want) > 0 && !slices.Contains(want, r):
		case why == "":
			return ""
		case line == "":
			line = why
		}
	}
	return line
}

func (s *server) repoMenu(ctx context.Context) repoMenu {
	if s.deps.Repos == nil {
		return repoMenu{}
	}
	list, sight := s.deps.Repos.List(ctx), sightOf(ctx)
	m := repoMenu{Note: strings.TrimSpace(list.Note(s.now()) + " " + sight.Note()), sight: sight}
	for _, repo := range list.Repos {
		if sight.Sees(repo) {
			m.Seen = append(m.Seen, repo)
		}
		if sight.Refusal(repo) == "" {
			m.Repos = append(m.Repos, repo)
		}
	}
	return m
}
