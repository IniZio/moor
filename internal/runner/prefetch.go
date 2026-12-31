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
// placed is the commit the repository's files were placed from before the session, so a repeated start answers it again.
type flight struct {
	fence  wire.Fence
	dir    string
	placed string
	// ref is the ref a forge clone started the checkout at, empty for its default branch's tip or a commit.
	ref    string
	cancel context.CancelFunc
	done   chan struct{}
	got    CheckedOut
	err    error
}

// failed is true once the checkout ended without a tree.
func (fl *flight) failed() bool {
	select {
	case <-fl.done:
		return fl.err != nil
	default:
		return false
	}
}

func (fl *flight) wait(ctx context.Context) (CheckedOut, error) {
	select {
	case <-fl.done:
		return fl.got, fl.err
	case <-ctx.Done():
		return CheckedOut{}, fmt.Errorf("wait for the checkout of %s: %w", fl.dir, ctx.Err())
	}
}

// beside is a checkout to run beside the session, with the mirror fill it borrows from and the commit placed from it.
type beside struct {
	repo   wire.Repo
	c      Checkout
	use    domain.GitCacheUse
	lim    domain.GitCacheLimits
	placed string
}

// placeRepos fills each repository's mirror and places its instruction files from it, and gives the commits they came
// from with the checkouts to run once the session is up. A repository with nothing placed is checked out now instead,
// so its files are there at launch. Neither a fill, a placement nor a checkout fails the start: each is a note.
// A repository the launch already brings in is left as it is, and one whose directory an earlier one took is refused.
func (r *Runner) placeRepos(ctx context.Context, j *job, s wire.TaskStart) ([]wire.RepoCommit, []beside) {
	var im wire.Images
	if s.Images != nil {
		im = *s.Images
	}
	commits := make([]wire.RepoCommit, 0, len(s.Repos))
	checkouts := make([]beside, 0, len(s.Repos))
	taken := map[string]wire.Repo{}
	for _, rs := range s.Repos {
		repo := domain.Repo{Host: domain.RepoHost(rs.Repo.Host), Path: domain.RepoPath(rs.Repo.Path)}
		dir := repo.Name()
		if first, ok := taken[dir]; ok {
			r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckoutFailed, domain.CheckoutDetail(dir, fmt.Sprintf("%s/%s has the name of %s/%s, so it needs a name of its own", rs.Repo.Host, rs.Repo.Path, first.Host, first.Path))))
			commits = append(commits, wire.RepoCommit{Repo: rs.Repo})
			continue
		}
		taken[dir] = rs.Repo
		if fl := r.flightOf(j, s.Fence, rs.Repo, dir); fl != nil {
			commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: fl.placed})
			continue
		}
		b := r.place(ctx, j, s, im, rs, repo)
		commit := b.placed
		if commit != "" {
			checkouts = append(checkouts, b)
		} else {
			co, err := r.checkOutBeside(ctx, j, s.Fence, b)
			commit = r.landed(j, s.Fence, b, co, err)
		}
		commits = append(commits, wire.RepoCommit{Repo: rs.Repo, Commit: commit})
	}
	return commits, checkouts
}

// place fills one repository's mirror and places its instruction files from it into its directory.
func (r *Runner) place(ctx context.Context, j *job, s wire.TaskStart, im wire.Images, rs wire.RepoStart, repo domain.Repo) beside {
	f := s.Fence
	b := r.fill(ctx, f, im, rs, repo, s.Git)
	if !b.use.Used() {
		return b
	}
	var err error
	if b.placed, err = r.cfg.Host.Place(ctx, Place{Fence: f, Images: im, Repo: repo, Dir: b.c.Dir, Commit: rs.Commit, Files: instructionFiles}); err != nil {
		r.send(j, f, domain.NoteText(domain.PhaseCheckoutFailed, domain.CheckoutDetail(b.c.Dir, "place "+fmt.Sprint(instructionFiles)+": "+err.Error())))
	}
	return b
}

// fill fills one repository's mirror and gives the checkout of its directory that borrows from it.
func (r *Runner) fill(ctx context.Context, f wire.Fence, im wire.Images, rs wire.RepoStart, repo domain.Repo, git *wire.GitIdentity) beside {
	c := r.checkoutOf(f.Task, rs.Repo, rs.Ref, rs.Commit, git)
	c.Dir, c.Reader = repo.Name(), &Reader{Fence: f, Images: im}
	use, err := r.cfg.Host.FillGitCache(ctx, GitCacheFill{Fence: f, Images: im, Repo: repo, URL: c.URL, GitCache: r.cfg.GitCache})
	if err != nil {
		use = domain.NewGitCacheNotUsed(err.Error())
	}
	b := beside{repo: rs.Repo, c: c, use: use, lim: use.CheckoutLimits(rs.Ref, rs.Commit, r.cfg.GitCache.Limits)}
	if use.Used() {
		b.c.Reader.Mirror, b.c.Reader.MirrorBound = repo, b.lim.CheckoutBound
	}
	return b
}

// fly starts each checkout beside the session, on the runner's context.
func (r *Runner) fly(j *job, f wire.Fence, checkouts []beside) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.flights == nil {
		j.flights = map[wire.Repo]*flight{}
	}
	for _, b := range checkouts {
		ctx, cancel := context.WithCancel(r.ctx)
		fl := &flight{fence: f, dir: b.c.Dir, placed: b.placed, cancel: cancel, done: make(chan struct{})}
		j.flights[b.repo] = fl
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
			r.send(j, f, domain.NoteText(domain.PhaseCheckoutFailed, domain.CheckoutDetail(b.c.Dir, err.Error())))
		}
		return co, fmt.Errorf("check out %s: %w", b.c.Dir, err)
	}
	r.send(j, f, domain.NoteText(domain.PhaseCheckout, domain.CheckoutDetail(b.c.Dir, co.What)))
	use := b.use.Checked(co.Mirror, b.lim)
	r.send(j, f, use.Note())
	if use.State() == domain.GitCacheBroken {
		r.removeMirror(ctx, domain.Repo{Host: domain.RepoHost(b.repo.Host), Path: domain.RepoPath(b.repo.Path)})
	}
	return co, nil
}

// landed keeps a checkout the launch ran before its session as a flight already done, so a clone of the repository
// joins it, and gives its commit, empty when it failed.
func (r *Runner) landed(j *job, f wire.Fence, b beside, co CheckedOut, err error) string {
	fl := &flight{fence: f, dir: b.c.Dir, placed: co.Head, cancel: func() {}, done: make(chan struct{}), got: co, err: err}
	close(fl.done)
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.flights == nil {
		j.flights = map[wire.Repo]*flight{}
	}
	j.flights[b.repo] = fl
	return co.Head
}

// flightOf is the launch's checkout of repo into dir, nil when none was started.
func (r *Runner) flightOf(j *job, f wire.Fence, repo wire.Repo, dir string) *flight {
	r.mu.Lock()
	defer r.mu.Unlock()
	fl := j.flights[repo]
	if fl == nil || fl.fence != f || fl.dir != dir {
		return nil
	}
	return fl
}

// land cancels the task's checkouts of every launch but keep and waits for each to end, so nothing they start
// outlives a down or reaches into the next launch.
func (r *Runner) land(j *job, keep wire.Fence) {
	r.mu.Lock()
	var ending []*flight
	for repo, fl := range j.flights {
		if fl.fence != keep {
			ending = append(ending, fl)
			delete(j.flights, repo)
		}
	}
	r.mu.Unlock()
	for _, fl := range ending {
		fl.cancel()
		<-fl.done
	}
}

// joinFlight waits for the launch's checkout of repo into dir, and says whether it checked the tree out. With none
// running, or after a failed one, the Box checks out itself.
func (r *Runner) joinFlight(ctx context.Context, j *job, f wire.Fence, repo wire.Repo, dir string) (CheckedOut, bool, error) {
	fl := r.flightOf(j, f, repo, dir)
	if fl == nil {
		return CheckedOut{}, false, nil
	}
	co, err := fl.wait(ctx)
	if ctx.Err() != nil {
		return co, false, err
	}
	return co, err == nil, nil
}
