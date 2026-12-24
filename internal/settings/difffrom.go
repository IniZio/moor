package settings

import (
	"context"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
)

// DiffFrom is every line of text against version base, empty before the first save, as Diff shows them.
func (s *Service) DiffFrom(ctx context.Context, base int, text string) ([]domain.DiffLine, error) {
	before := ""
	if base > 0 {
		versions, err := s.store.SettingsVersions(ctx)
		if err != nil {
			return nil, fmt.Errorf("list settings versions: %w", err)
		}
		i := slices.IndexFunc(versions, func(v domain.SettingsVersion) bool { return v.N == base })
		if i < 0 {
			return nil, fmt.Errorf("settings v%d: %w", base, domain.ErrNotFound)
		}
		before = versions[i].Text
	}
	return Diff(before, text), nil
}
