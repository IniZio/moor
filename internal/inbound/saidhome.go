package inbound

import (
	"context"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// homed is route as this portal takes it. A thread with no repository of its own starts its task on the organisation
// home, which holds there only what the home's settings give prompts when the channel names the home, and asks which
// repository as before when the home is no repository or such starts are off.
func (s *Service) homed(route domain.Route) domain.Route {
	switch {
	case route.Kind != domain.RouteThread:
		return route
	case !s.d.ThreadStarts || !s.d.HomeRepo.Complete():
		return domain.Route{Kind: domain.RouteAsk, Choices: route.Choices}
	}
	route.Repo = s.d.HomeRepo
	return route
}

type forgeRead struct {
	grants  []domain.ForgeGrant
	version int
	err     error
}

// pinAmong reads now what forge says of each repository of among, and gives cfg that answers those from the read, so a
// start on no repository of its own reads no settings inside its transaction. Any other repository is read as cfg did.
func pinAmong(ctx context.Context, cfg task.Config, forge func(context.Context, domain.Repo) ([]domain.ForgeGrant, int, error), among []domain.Repo) task.Config {
	if forge == nil || len(among) == 0 {
		return cfg
	}
	read := make(map[domain.Repo]forgeRead, len(among))
	for _, repo := range among {
		var r forgeRead
		r.grants, r.version, r.err = forge(ctx, repo)
		read[repo] = r
	}
	pinned := cfg.PromptForge
	cfg.PromptForge = func(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
		if r, ok := read[repo]; ok {
			return r.grants, r.version, r.err
		}
		return pinned(ctx, repo)
	}
	return cfg
}
