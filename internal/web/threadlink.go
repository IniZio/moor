package web

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
)

// linkLines are what the person reads of the link c beside its diff, none for any other change.
func (s *server) linkLines(ctx context.Context, c domain.SpecChange) []string {
	if c.SetsUp() {
		return domain.HeldChangeLines(c.Repo)
	}
	if !c.Links() || s.deps.PromptSettings == nil {
		return nil
	}
	prompts, _, err := s.deps.PromptSettings.PromptForge(ctx, c.Repo)
	if err != nil {
		return []string{"What Apply gives this thread could not be read: " + err.Error()}
	}
	return domain.LinkLines(c.Repo, domain.AmongGrants(c.Repo, prompts))
}
