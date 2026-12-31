package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// defaultCloneWait bounds a forge clone's mirror fill and checkout together.
const defaultCloneWait = 10 * time.Minute

// forgeClone brings one repository's work tree in beside the running session, as a prefetch start does, and answers
// its directory and commit. A clone of a repository whose checkout is in flight or done joins it, and one at another ref
// is refused unless the ref names the commit checked out. The ref is checked again, since the runner trusts no peer to
// have checked it.
func (r *Runner) forgeClone(st Stream) error {
	var s wire.ForgeClone
	if err := decode(st, &s); err != nil {
		return err
	}
	repo := domain.Repo{Host: domain.RepoHost(s.Repo.Repo.Host), Path: domain.RepoPath(s.Repo.Repo.Path)}
	if err := cloneAskProblem(repo, s.Repo.Ref); err != nil {
		return err
	}
	h, found, err := r.held(r.ctx, s.Task)
	if err != nil {
		return err
	}
	if !found || h.Fence != s.Fence {
		return &wire.Error{Code: wire.CodeRefused, Msg: wire.NoLaunch}
	}
	fl, err := r.cloneFlight(r.job(s.Task), s, repo)
	if err != nil {
		return err
	}
	co, err := fl.wait(r.ctx)
	if err != nil {
		return asRefusal(err)
	}
	if s.Repo.Ref != fl.ref {
		if err := domain.RefAt(repo, domain.Commit(co.Head), s.Repo.Ref); err != nil {
			return &wire.Error{Code: wire.CodeRefused, Msg: strings.TrimPrefix(err.Error(), domain.ErrRefused.Error()+": ")}
		}
	}
	return reply(st, wire.ForgeCloneReply{Dir: fl.dir, Commit: co.Head})
}

func cloneAskProblem(repo domain.Repo, ref string) error {
	if !repo.Complete() {
		return &wire.Error{Code: wire.CodeBadRequest, Msg: "a forge clone names no repository"}
	}
	if ref == "" {
		return nil
	}
	if _, err := domain.ParseForgeRef(ref); err != nil {
		return &wire.Error{Code: wire.CodeBadRequest, Msg: err.Error()}
	}
	return nil
}

// asRefusal gives a checkout that failed as a refusal whose message the agent reads.
func asRefusal(err error) error {
	var we *wire.Error
	if errors.As(err, &we) {
		return we
	}
	return &wire.Error{Code: wire.CodeRefused, Msg: err.Error()}
}

// cloneFlight is the launch's checkout of the repository: the one in flight or done, or a new one in place of none or a
// failed one. A repository whose directory another of the launch took is refused, as is any while the task is stopping,
// whose down lands each checkout it holds.
func (r *Runner) cloneFlight(j *job, s wire.ForgeClone, repo domain.Repo) (*flight, error) {
	dir := repo.Name()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := cloneRefusal(j, s, repo); err != nil {
		return nil, err
	}
	if fl := j.flights[s.Repo.Repo]; fl != nil && fl.fence == s.Fence && !fl.failed() {
		return fl, nil
	}
	if j.flights == nil {
		j.flights = map[wire.Repo]*flight{}
	}
	wait := cmp.Or(r.cfg.CloneWait, defaultCloneWait)
	ctx, cancel := context.WithTimeout(r.ctx, wait)
	fl := &flight{fence: s.Fence, dir: dir, ref: s.Repo.Ref, cancel: cancel, done: make(chan struct{})}
	j.flights[s.Repo.Repo] = fl
	r.wg.Go(func() {
		defer close(fl.done)
		defer cancel()
		fl.got, fl.err = r.clone(ctx, j, s, repo)
		if fl.err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			fl.err = &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("checking out %s took longer than %v, so it stopped", dir, wait)}
		}
	})
	return fl, nil
}

// cloneRefusal is why the launch starts no checkout of repo, nil when it may. The caller holds r.mu.
func cloneRefusal(j *job, s wire.ForgeClone, repo domain.Repo) error {
	if j.stopping > 0 {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the task is stopping, so it checks nothing out"}
	}
	for other, fl := range j.flights {
		if fl.fence == s.Fence && fl.dir == repo.Name() && other != s.Repo.Repo {
			return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("%s/%s has the name of %s/%s, so it needs a name of its own", repo.Host, repo.Path, other.Host, other.Path)}
		}
	}
	return nil
}

// clone fills the repository's mirror and checks its tree out from it, as prefetch does for a repository with nothing
// placed: a repository cloned mid-run gives its instruction files only to an agent that reads them.
func (r *Runner) clone(ctx context.Context, j *job, s wire.ForgeClone, repo domain.Repo) (CheckedOut, error) {
	var im wire.Images
	if s.Images != nil {
		im = *s.Images
	}
	b := r.fill(ctx, s.Fence, im, s.Repo, repo, s.Git)
	b.c.Guard = domain.IsHeldBox(domain.TaskID(s.Task))
	return r.checkOutBeside(ctx, j, s.Fence, b)
}
