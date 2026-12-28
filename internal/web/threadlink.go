package web

import (
	"context"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// linkLines are what the person reads of the link c beside its diff, none for any other change.
func (s *server) linkLines(ctx context.Context, c domain.SpecChange) []string {
	if c.SetsUp() {
		return domain.SetupLines(c.Repo)
	}
	if !c.Links() || s.deps.PromptSettings == nil {
		return nil
	}
	prompts, _, err := s.deps.PromptSettings.PromptForge(ctx, c.Repo)
	if err != nil {
		return []string{"What Apply gives this thread could not be read: " +
			conversation.Words(ctx, err, "moor could not read the repository's settings", "prompt settings not read", "repo", c.Repo)}
	}
	return domain.LinkLines(c.Repo, domain.AmongGrants(c.Repo, prompts))
}
