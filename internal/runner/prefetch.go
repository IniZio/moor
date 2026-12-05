package runner

import (
	"context"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// instructionFiles are what each repository gives the agent before it starts.
var instructionFiles = []string{"CLAUDE.md", "AGENTS.md"}

// flight is one repository's checkout beside the session: running until done closes, then checked out or failed in
// got and err. A Box start of the launch waits on it instead of checking out; a stop cancels it and waits for done.
type flight struct {
	fence  wire.Fence
	dir    string
	cancel context.CancelFunc
	done   chan struct{}
	got    CheckedOut
	err    error
}

func (fl *flight) wait(ctx context.Context) (CheckedOut, error) {
	select {
	case <-fl.done:
		return fl.got, fl.err
	case <-ctx.Done():
		return CheckedOut{}, fmt.Errorf("wait for the checkout of %s: %w", fl.dir, ctx.Err())
	}
}

// beside is a checkout to run beside the session, with the mirror fill it borrows from.
type beside struct {
	c   Checkout
	use domain.GitCacheUse
	lim domain.GitCacheLimits
}

// placeRepos fills each repository's mirror and places its instruction files from it, and gives the commits they came
// from with the checkouts to run once the session is up. Neither a fill nor a placement fails the start: each is a note.
func (r *Runner) placeRepos(ctx context.Context, j *job, s wire.TaskStart) ([]wire.RepoCommit, []beside) {
	var im wire.Images
	if s.Images != nil {
		im = *s.Images
	}
	commits := make([]wire.RepoCommit, 0, len(s.Repos))
	checkouts := make([]beside, 0, len(s.Repos))
	for _, rs := range s.Repos {
		repo := domain.Repo{Host: domain.RepoHost(rs.Repo.Host), Path: domain.RepoPath(rs.Repo.Path)}
		c := r.checkoutOf(s.Task, rs.Repo, rs.Ref, rs.Commit)
		c.Dir, c.Reader = repo.Name(), &Reader{Fence: s.Fence, Images: im}
		use, err := r.cfg.Host.FillGitCache(ctx, GitCacheFill{Fence: s.Fence, Images: im, Repo: repo, URL: c.URL, GitCache: r.cfg.GitCache})
		if err != nil {
			use = domain.NewGitCacheNotUsed(err.Error())
		}
		commit, lim := "", use.CheckoutLimits(rs.Ref, rs.Commit, r.cfg.GitCache.Limits)
		if use.Used() {
			c.Reader.Mirror, c.Reader.MirrorBound = repo, lim.CheckoutBound
			if commit, err = r.cfg.Host.Place(ctx, Place{Fence: s.Fence, Images: im, Repo: repo, Dir: c.Dir, Commit: rs.Commit, Files: instructionFiles}); err != nil {
				r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckoutFailed, c.Dir+": place "+fmt.Sprint(instructionFiles)+": "+err.Error()))
			}
		}
		commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: commit})
		checkouts = append(checkouts, beside{c, use, lim})
	}
	return commits, checkouts
}

// fly starts each checkout beside the session, on the runner's context, unless one of the same launch runs or ran.
func (r *Runner) fly(j *job, f wire.Fence, checkouts []beside) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.flights == nil {
		j.flights = map[string]*flight{}
	}
	for _, b := range checkouts {
		if fl := j.flights[b.c.Dir]; fl != nil && fl.fence == f {
			continue
		}
		ctx, cancel := context.WithCancel(r.ctx)
		fl := &flight{fence: f, dir: b.c.Dir, cancel: cancel, done: make(chan struct{})}
		j.flights[b.c.Dir] = fl
		r.wg.Go(func() {
			defer close(fl.done)
			defer cancel()
			fl.got, fl.err = r.checkOutBeside(ctx, j, f, b)
		})
	}
}

// checkOutBeside runs one flight's checkout and notes how it ended. A broken mirror is removed, as before a Box.
func (r *Runner) checkOutBeside(ctx context.Context, j *job, f wire.Fence, b beside) (CheckedOut, error) {
	co, err := r.cfg.Host.Checkout(ctx, b.c)
	if err != nil {
		if ctx.Err() == nil {
			r.send(j, f, domain.NoteText(domain.PhaseCheckoutFailed, b.c.Dir+": "+err.Error()))
		}
		return co, fmt.Errorf("check out %s: %w", b.c.Dir, err)
	}
	r.send(j, f, domain.NoteText(domain.PhaseCheckout, b.c.Dir+": "+co.What))
	use := b.use.Checked(co.Mirror, b.lim)
	r.send(j, f, use.Note())
	if use.State() == domain.GitCacheBroken {
		r.removeMirror(ctx, b.c.Reader.Mirror)
	}
	return co, nil
}

// flightOf is the launch's checkout of repo, nil when none was started.
func (r *Runner) flightOf(j *job, f wire.Fence, repo wire.Repo) *flight {
	r.mu.Lock()
	defer r.mu.Unlock()
	fl := j.flights[domain.Repo{Path: domain.RepoPath(repo.Path)}.Name()]
	if fl == nil || fl.fence != f {
		return nil
	}
	return fl
}

// land cancels the task's checkouts and waits for each to end, so nothing they start outlives a down.
func (r *Runner) land(j *job) {
	r.mu.Lock()
	flights := j.flights
	j.flights = nil
	r.mu.Unlock()
	for _, fl := range flights {
		fl.cancel()
		<-fl.done
	}
}

// joinFlight waits for the launch's checkout of repo. It gives the work tree's directory, empty with no flight, and
// whether the flight checked it out; after a failed one the Box checks out itself.
func (r *Runner) joinFlight(ctx context.Context, j *job, f wire.Fence, repo wire.Repo) (CheckedOut, string, bool, error) {
	fl := r.flightOf(j, f, repo)
	if fl == nil {
		return CheckedOut{}, "", false, nil
	}
	co, err := fl.wait(ctx)
	if ctx.Err() != nil {
		return co, fl.dir, false, err
	}
	return co, fl.dir, err == nil, nil
}
