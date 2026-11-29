package warm

import (
	"context"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Store keeps the warm_states rows, as storetest.WarmStore says.
type Store interface {
	QueueWarm(ctx context.Context, w domain.WarmRow) (bool, error)
	NextWarm(ctx context.Context, machine domain.RunnerID) (domain.WarmRow, bool, error)
	EndWarm(ctx context.Context, w domain.WarmRow) error
	WarmStates(ctx context.Context, repo domain.Repo, machine domain.RunnerID) ([]domain.WarmRow, error)
	UsedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, at time.Time) error
	WarmPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error)
	DropQueuedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID) error
}

// Forge reads a repository's default branch head and its dependency files there, with no checkout.
type Forge interface {
	DefaultHead(ctx context.Context, repo domain.Repo) (domain.WarmHead, error)
}

// HomeRepo is what the team's home says of one repository at Commit.
type HomeRepo struct {
	Commit  domain.Commit
	Setup   string
	Patches []domain.Patch
}

// Bare is true when the home gives the repository no setup line and no patches, so a build would commit the plain
// toolbox image.
func (h HomeRepo) Bare() bool { return h.Setup == "" && len(h.Patches) == 0 }

// Home reads the team's home at a commit, or at its newest copy for an empty commit or one it no longer holds.
type Home interface {
	Repository(commit domain.Commit, repo domain.Repo) (HomeRepo, error)
}

type Allowed interface {
	Allowed(ctx context.Context) ([]domain.Repo, error)
}

type Clock interface {
	Now() time.Time
}
