package repospec

import (
	"context"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// ToolsChanged says whether text changes the tool servers of version base of the repository's spec, from the settings
// both parse to, so however the YAML spells the tools key. A base that no longer reads has no tools. Text that does
// not parse changes none, since Apply refuses it.
func (s *Service) ToolsChanged(ctx context.Context, repo domain.Repo, base int, text string) (bool, error) {
	before, err := s.versionText(ctx, repo, base)
	if err != nil {
		return false, err
	}
	was, _, err := s.parser.Read(before)
	if err != nil {
		was = domain.RepoSpec{}
	}
	now, err := s.parser.Parse(text)
	if err != nil {
		return false, nil
	}
	return !slices.Equal(was.Tools, now.Tools), nil
}
