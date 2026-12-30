package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// heldBoxRuns refuses a start in the held Box in unless that Box's container runs. A start that names none passes.
func (r *Runner) heldBoxRuns(ctx context.Context, in *wire.Fence) error {
	if in == nil {
		return nil
	}
	h, _, err := r.held(ctx, in.Task)
	if err != nil {
		return err
	}
	if boxState(h, domain.MainBox) != running {
		return &wire.Error{Code: wire.CodeRefused, Msg: "The Box this task works in is not running. Start the Box, then start the task again."}
	}
	return nil
}

// checkOutIn checks each repository of s out in the held Box s.In at /workspace/<name>, keeping a tree moor checked out
// there before and refusing one it did not, and runs the setup line of a start without prefetch in that tree.
func (r *Runner) checkOutIn(ctx context.Context, j *job, s wire.TaskStart) (wire.TaskStartReply, error) {
	var out wire.TaskStartReply
	repos := s.Repos
	if !s.Prefetch {
		repos = nil
		if s.Repo != (wire.Repo{}) {
			repos = []wire.RepoStart{{Repo: s.Repo, Ref: s.Ref, Commit: s.Commit}}
		}
	}
	commits := make([]wire.RepoCommit, 0, len(repos))
	var dir string
	for _, rs := range repos {
		dir = domain.Repo{Host: domain.RepoHost(rs.Repo.Host), Path: domain.RepoPath(rs.Repo.Path)}.Name()
		c := r.checkoutOf(s.In.Task, rs.Repo, rs.Ref, rs.Commit)
		c.Dir, c.Guard = dir, true
		co, err := r.cfg.Host.Checkout(ctx, c)
		if refused := (*domain.StartRefusedError)(nil); errors.As(err, &refused) {
			return out, &wire.Error{Code: wire.CodeRefused, Msg: refused.Reason}
		}
		if err != nil {
			return out, fmt.Errorf("check out %s in the held Box: %w", dir, err)
		}
		r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckout, domain.CheckoutDetail(dir, co.What)))
		commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: co.Head})
		out.Commit = co.Head
	}
	if s.Prefetch {
		out.Commit, out.Prefetched = "", &wire.Prefetched{Commits: commits}
		return out, nil
	}
	if len(repos) == 0 {
		return out, nil
	}
	b := boxSpecOf(s)
	b.Dir = dir
	_, err := r.setUp(ctx, j, s.Fence, s.In.Task, domain.MainBox, b)
	return out, err
}
