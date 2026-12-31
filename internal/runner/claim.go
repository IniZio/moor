package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// readyHeldBox refuses a start in the held Box s.In unless that Box's container runs, then empties its share for the
// task's first launch there. A start that names none passes.
func (r *Runner) readyHeldBox(ctx context.Context, s wire.TaskStart) error {
	if s.In == nil {
		return nil
	}
	h, _, err := r.held(ctx, s.In.Task)
	if err != nil {
		return err
	}
	if boxState(h, domain.MainBox) != running {
		return &wire.Error{Code: wire.CodeRefused, Msg: "The Box this task works in is not running. Start the Box, then start the task again."}
	}
	return r.freshShare(ctx, s)
}

// freshShare empties the held Box's share before the first launch of s's task in it, so its desk finds nothing an earlier
// task left there, such as the session id its launcher would resume. Emptied before the desk is made, a launch the host
// holds any part of has found it empty, so a repeated or resumed start keeps what the task wrote since.
func (r *Runner) freshShare(ctx context.Context, s wire.TaskStart) error {
	h, _, err := r.held(ctx, s.Task)
	if err != nil || slices.ContainsFunc(h.Parts, func(p Part) bool { return p.State != Missing }) {
		return err
	}
	if err := r.cfg.Host.ClearShare(ctx, s.In.Task); err != nil {
		return fmt.Errorf("runner: empty the share of the Box %s: %w", s.In.Task, err)
	}
	return nil
}

// checkOutOne checks rs out in the held Box s.In, and gives its work tree and what the checkout found.
func (r *Runner) checkOutOne(ctx context.Context, j *job, s wire.TaskStart, rs wire.RepoStart) (string, CheckedOut, error) {
	dir := domain.Repo{Host: domain.RepoHost(rs.Repo.Host), Path: domain.RepoPath(rs.Repo.Path)}.Name()
	c := r.checkoutOf(s.In.Task, rs.Repo, rs.Ref, rs.Commit, s.Git)
	c.Dir, c.Guard = dir, true
	co, err := r.cfg.Host.Checkout(ctx, c)
	if refused := (*domain.StartRefusedError)(nil); errors.As(err, &refused) {
		return dir, co, &wire.Error{Code: wire.CodeRefused, Msg: refused.Reason}
	}
	if err != nil {
		return dir, co, fmt.Errorf("check out %s in the held Box: %w", dir, err)
	}
	r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckout, domain.CheckoutDetail(dir, co.What)))
	return dir, co, nil
}

// checkOutIn checks each repository of s out in the held Box s.In at /workspace/<name>, keeping a tree moor checked out
// there before and refusing one it did not, then runs the setup line in the tree of s.Repo unless a line ended there
// before. A failed line is told in the task's notes, and the task starts all the same.
func (r *Runner) checkOutIn(ctx context.Context, j *job, s wire.TaskStart) (wire.TaskStartReply, error) {
	var out wire.TaskStartReply
	repos := heldRepos(s)
	commits := make([]wire.RepoCommit, 0, len(repos))
	b := boxSpecOf(s)
	kept := true
	for _, rs := range repos {
		dir, co, err := r.checkOutOne(ctx, j, s, rs)
		if err != nil {
			return out, err
		}
		out.Commit = co.Head
		commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: co.Head})
		if rs.Repo == s.Repo {
			b.Dir, kept = dir, co.Kept
		}
	}
	if s.Prefetch {
		out.Commit, out.Prefetched = "", &wire.Prefetched{Commits: commits}
	}
	if kept {
		return out, nil
	}
	_, err := r.setUp(ctx, j, s.Fence, s.In.Task, domain.MainBox, b)
	if se := (*setupError)(nil); errors.As(err, &se) {
		err = nil
	}
	return out, err
}

// heldRepos are the repositories s checks out in its held Box: its Repos with prefetch, else its Repo, when it has one.
func heldRepos(s wire.TaskStart) []wire.RepoStart {
	if s.Prefetch {
		return s.Repos
	}
	if s.Repo == (wire.Repo{}) {
		return nil
	}
	return []wire.RepoStart{{Repo: s.Repo, Ref: s.Ref, Commit: s.Commit}}
}
