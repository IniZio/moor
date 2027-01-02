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
	ClaimWarm(ctx context.Context, w domain.WarmRow) (bool, error)
	EndWarm(ctx context.Context, w domain.WarmRow) error
	MoveWarm(ctx context.Context, from domain.WarmPhase, w domain.WarmRow) (bool, error)
	WarmStates(ctx context.Context, repo domain.Repo, machine domain.RunnerID) ([]domain.WarmRow, error)
	UsedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, at time.Time) error
	WarmPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error)
	DropQueuedWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID) error
	// TaskPlaces lists the pairs a task ran on since the time, which holds for a repository that has no warm row.
	TaskPlaces(ctx context.Context, since time.Time) ([]domain.WarmPlace, error)
	MachineWarm(ctx context.Context, machine domain.RunnerID) ([]domain.WarmRow, error)
	// DropWarm removes the pair's rows of the keys, except one that is building.
	DropWarm(ctx context.Context, repo domain.Repo, machine domain.RunnerID, keys []string) error
	AllWarm(ctx context.Context) ([]domain.WarmRow, error)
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
	Skills  int
}

// Bare is true when the home gives the repository no setup line and no patches, so a build would commit the plain
// toolbox image.
func (h HomeRepo) Bare() bool { return h.Setup == "" && len(h.Patches) == 0 }

// Home reads the team's home at a commit, or at its newest copy for an empty commit or one it no longer holds.
type Home interface {
	Repository(commit domain.Commit, repo domain.Repo) (HomeRepo, error)
	Folders() ([]domain.Repo, error)
}

// Mirrors lists every machine's git mirror rows.
type Mirrors interface {
	AllGitMirrors(ctx context.Context) ([]domain.MirrorRow, error)
}

type Allowed interface {
	Allowed(ctx context.Context) ([]domain.Repo, error)
}

// Machines lists the enrolled machines, which say whether their link is up.
type Machines interface {
	Machines(ctx context.Context) ([]domain.Machine, error)
}

type Clock interface {
	Now() time.Time
}
