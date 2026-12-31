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

// setUpIn runs b's setup line in the held Box in, in the work tree b.Dir when this task's start checked it out there and
// no line has worked in it since, and tells whether it did. A failure is told again without running, as for a task's own Box.
func (r *Runner) setUpIn(ctx context.Context, j *job, f wire.Fence, in string, b wire.BoxSpec) (bool, error) {
	i := slices.Index(j.unset, b.Dir)
	if i < 0 || b.Setup == "" {
		return false, nil
	}
	if _, err := r.setUp(ctx, j, f, in, domain.MainBox, b); err != nil {
		return true, err
	}
	j.unset = slices.Delete(j.unset, i, i+1)
	return true, nil
}

// checkOutOne checks rs out in the held Box s.In, and gives its work tree and commit. A tree a prefetch start made
// there waits for the task's first box start to run its setup line.
func (r *Runner) checkOutOne(ctx context.Context, j *job, s wire.TaskStart, rs wire.RepoStart) (string, string, error) {
	dir := domain.Repo{Host: domain.RepoHost(rs.Repo.Host), Path: domain.RepoPath(rs.Repo.Path)}.Name()
	c := r.checkoutOf(s.In.Task, rs.Repo, rs.Ref, rs.Commit)
	c.Dir, c.Guard = dir, true
	co, err := r.cfg.Host.Checkout(ctx, c)
	if refused := (*domain.StartRefusedError)(nil); errors.As(err, &refused) {
		return dir, "", &wire.Error{Code: wire.CodeRefused, Msg: refused.Reason}
	}
	if err != nil {
		return dir, "", fmt.Errorf("check out %s in the held Box: %w", dir, err)
	}
	r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckout, domain.CheckoutDetail(dir, co.What)))
	if !co.Kept && s.Prefetch {
		j.unset = append(j.unset, dir)
	}
	return dir, co.Head, nil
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
		var err error
		dir, out.Commit, err = r.checkOutOne(ctx, j, s, rs)
		if err != nil {
			return out, err
		}
		commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: out.Commit})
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
