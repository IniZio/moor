package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// homeNotice is the file the screens list a problem with the home under, since the problem belongs to no spec file.
const homeNotice = "team home"

// fetchTimeout bounds one fetch of the home, so a stalled server cannot hold the replica's one fetch for long.
const fetchTimeout = time.Minute

// homeRepo is the team's home fetched from its forge. Each replica keeps its own copy. A fetch that fails leaves
// the last good copy in place and shows why on the Tasks screen, beside the problems of the spec files.
type homeRepo struct {
	repo    domain.Repo
	branch  string
	gitBase string
	token   func(context.Context, domain.Repo) (string, error)
	allowed func(context.Context) ([]domain.Repo, error)
	fetch   func(context.Context, githome.Remote) (githome.Snapshot, error)
	// fetchSkill fetches one pin of the home's lock. pinned keeps what it gave for the pins judged since the last
	// fetch. pinMu guards pinned and is held while the fetch worker or a start judges pins.
	fetchSkill func(context.Context, githome.Remote, skillpack.Pin) (skillpack.Pack, error)
	pinMu      sync.Mutex
	pinned     map[skillpack.Pin]skillpack.Pack
	log        *slog.Logger

	mu      sync.Mutex
	changed func()
	snap    *githome.Snapshot
	kept    []heldSkills
	failure string
	closed  bool
	again   bool
	working bool
	ctx     context.Context
	stop    context.CancelFunc
	tasks   sync.WaitGroup
}

func newHomeRepo(cfg homeConfig, hub *githubApp) *homeRepo {
	return &homeRepo{
		repo: cfg.repo, branch: cfg.branch, gitBase: cfg.gitBase, token: hub.readToken, allowed: hub.svc.Allowed,
		fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: slog.Default(),
	}
}

// readToken mints a token of the settings' App that reads the one repository.
func (g *githubApp) readToken(ctx context.Context, repo domain.Repo) (string, error) {
	a, err := g.adapter(ctx)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	token, _, err := a.ReadToken(ctx, string(repo.Path))
	if err != nil {
		return "", fmt.Errorf("github: %w", err)
	}
	return token, nil
}

func (h *homeRepo) url(repo domain.Repo) string {
	base := h.gitBase
	if base == "" {
		base = "https://" + string(repo.Host)
	}
	return base + "/" + string(repo.Path) + ".git"
}

// start fetches the home at once and then every interval, until close. Both happen in the background, so the
// portal serves while the first fetch runs.
func (h *homeRepo) start(parent context.Context, interval time.Duration) {
	h.mu.Lock()
	h.ctx, h.stop = context.WithCancel(parent)
	h.mu.Unlock()
	h.refreshSoon()
	h.tasks.Add(1)
	go func() {
		defer h.tasks.Done()
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-h.ctx.Done():
				return
			case <-tick.C:
				h.refreshSoon()
			}
		}
	}()
}

// close stops fetching and waits for a fetch under way.
func (h *homeRepo) close() {
	h.mu.Lock()
	h.closed = true
	stop := h.stop
	h.mu.Unlock()
	if stop != nil {
		stop()
	}
	h.tasks.Wait()
}

// refreshSoon asks for a fetch. Asks that come while one runs make one more after it, which reads the newest push.
func (h *homeRepo) refreshSoon() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.again = true
	if h.working || h.closed {
		return
	}
	h.working = true
	h.tasks.Add(1)
	go func() {
		defer h.tasks.Done()
		for h.next() {
			_ = h.refresh(h.ctx)
		}
	}()
}

// next says whether a fetch is asked for, and ends the worker when none is.
func (h *homeRepo) next() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.again || h.closed {
		h.working = false
		return false
	}
	h.again = false
	return true
}

// refresh fetches the home once. A failure keeps the last good copy and is the notice the screens show.
func (h *homeRepo) refresh(ctx context.Context) error {
	pullCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	snap, err := h.pull(pullCtx)
	cancel()
	if err != nil {
		h.mu.Lock()
		h.failure = err.Error()
		h.mu.Unlock()
		h.log.Warn("team home not fetched", "repo", h.repo, "err", err)
		return err
	}
	allowed, failed := h.allowed(ctx)
	h.pinMu.Lock()
	pack, _, fetched := h.withPins(ctx, snap, allowed, failed)
	h.pinned = fetched
	// mu is taken before pinMu is let go, so a start's newer judgment of the pins is never overwritten by this one.
	h.mu.Lock()
	h.pinMu.Unlock()
	moved := h.snap == nil || h.snap.Commit != snap.Commit
	h.remember(snap, pack)
	snap.Skills = pack
	h.snap, h.failure = &snap, ""
	changed := h.changed
	h.mu.Unlock()
	if moved {
		h.log.Info("team home fetched", "repo", h.repo, "branch", snap.Branch, "commit", domain.Commit(snap.Commit).Short())
		if changed != nil {
			changed()
		}
	}
	return nil
}

// onChange calls fn after each fetch that finds a new commit.
func (h *homeRepo) onChange(fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changed = fn
}

func (h *homeRepo) pull(ctx context.Context) (githome.Snapshot, error) {
	token, err := h.token(ctx, h.repo)
	if err != nil {
		return githome.Snapshot{}, err
	}
	snap, err := h.fetch(ctx, githome.Remote{URL: h.url(h.repo), Branch: h.branch, Token: token})
	if err != nil {
		return githome.Snapshot{}, errors.New(strings.ReplaceAll(err.Error(), token, "***"))
	}
	return snap, nil
}

// Pushed refreshes the home when the push is to the branch it follows, which is the named branch, or else the
// branch of the copy it holds, or any branch while it holds none.
func (h *homeRepo) Pushed(repo domain.Repo, branch string) {
	if repo != h.repo || (h.followed() != "" && branch != h.followed()) {
		return
	}
	h.log.Info("push to the team home", "repo", repo, "branch", branch)
	h.refreshSoon()
}

func (h *homeRepo) followed() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.branch != "":
		return h.branch
	case h.snap != nil:
		return h.snap.Branch
	}
	return ""
}

// TaskSpecs lists the specs of the copy the replica holds, each with its commit, and one more entry that says why
// the copy is missing or old when the last fetch failed or none has finished.
func (h *homeRepo) TaskSpecs(ctx context.Context) ([]domain.SpecFile, error) {
	h.mu.Lock()
	snap, failure := h.snap, h.failure
	h.mu.Unlock()
	var out []domain.SpecFile
	if snap != nil {
		files, err := yamlfile.NewHome(snap.Files).TaskSpecs(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the team home: %w", err)
		}
		for i := range files {
			files[i].Commit = domain.Commit(snap.Commit)
		}
		out = append(files, skillsProblem(snap.Skills)...)
	}
	if problem := h.problem(snap, failure); problem != "" {
		out = append(out, domain.SpecFile{File: homeNotice, Problem: problem})
	}
	return out, nil
}

func (h *homeRepo) problem(snap *githome.Snapshot, failure string) string {
	switch {
	case failure != "" && snap != nil:
		return fmt.Sprintf("The team home %s could not be fetched again: %s. The task specs are those of commit %s.", h.repo, failure, domain.Commit(snap.Commit).Short())
	case failure != "":
		return fmt.Sprintf("The team home %s could not be fetched: %s. There are no task specs.", h.repo, failure)
	case snap == nil:
		return fmt.Sprintf("The team home %s is being fetched. There are no task specs yet.", h.repo)
	}
	return ""
}

// Unplaced judges the pins of the home commit again by the allowed list as it is now, so a settings save counts at
// the next start with no new home commit. It keeps the result for the desk and gives the line of each pin left out.
func (h *homeRepo) Unplaced(ctx context.Context, commit domain.Commit) (string, error) {
	h.mu.Lock()
	held, _, ok := h.heldAt(commit)
	h.mu.Unlock()
	if !ok {
		return "", errHomeNotFetched
	}
	if held.home.Lock == nil {
		return "", nil
	}
	allowed, err := h.allowed(ctx)
	if err != nil {
		return "", fmt.Errorf("read the allowed repositories: %w", err)
	}
	h.pinMu.Lock()
	defer h.pinMu.Unlock()
	pack, unplaced, fetched := h.withPins(ctx, held.home, allowed, nil)
	if h.pinned == nil {
		h.pinned = map[skillpack.Pin]skillpack.Pack{}
	}
	maps.Copy(h.pinned, fetched)
	h.mu.Lock()
	h.keep(held.commit, pack)
	h.mu.Unlock()
	return strings.Join(unplaced, " "), nil
}

// withPins adds the skills the lock of the home commit pins, judged by the allowed list given. Each pin fails alone,
// with its reason among the skills' problems and in unplaced. fetched holds the pins fetched, whose commits cannot
// change. The caller holds h.pinMu.
func (h *homeRepo) withPins(ctx context.Context, snap githome.Snapshot, allowed []domain.Repo, failed error) (pack skillpack.Pack, unplaced []string, fetched map[skillpack.Pin]skillpack.Pack) {
	if snap.Lock == nil {
		return snap.Skills, nil, nil
	}
	entries, problems := yamlfile.SkillsLock(snap.Lock)
	packs := make([]skillpack.Pack, 0, len(entries)+len(problems))
	for _, p := range problems {
		packs = append(packs, skillpack.Pack{Problem: "A pinned skill is not placed: " + skillpack.LockFile + " " + p + "."})
	}
	fetched = map[skillpack.Pin]skillpack.Pack{}
	for _, e := range entries {
		pin := skillpack.Pin{Repo: e.Repo.String(), Commit: e.Commit, Path: e.Path, Name: e.Name}
		pack, ok := h.pin(ctx, snap.Skills, e.Repo, pin, allowed, failed)
		if ok {
			fetched[pin] = pack
		}
		packs = append(packs, pack)
	}
	for _, p := range packs {
		if p.Problem != "" {
			unplaced = append(unplaced, p.Problem)
		}
	}
	return snap.Skills.With(packs...), unplaced, fetched
}

// pin is the pack of one pin. fetched is true when it holds what the pin's commit gave, which never changes.
func (h *homeRepo) pin(ctx context.Context, home skillpack.Pack, repo domain.Repo, pin skillpack.Pin, allowed []domain.Repo, failed error) (skillpack.Pack, bool) {
	switch held, ok := h.pinned[pin]; {
	case !skillpack.ValidName(pin.Name):
		return pin.Refused("the name is not lower case letters, digits and hyphens"), false
	case slices.Contains(home.Names, pin.Name):
		return pin.Refused(skillpack.Dir + "/" + pin.Name + " in the home has its name"), false
	case failed != nil:
		return pin.Refused("the allowed repositories could not be read: " + failed.Error()), false
	case !slices.Contains(allowed, repo):
		return pin.Refused(string(repo.Path) + " is not in the settings' allowed repositories"), false
	case ok:
		return held, true
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	token, err := h.token(ctx, repo)
	if err == nil {
		var pack skillpack.Pack
		if pack, err = h.fetchSkill(ctx, githome.Remote{URL: h.url(repo), Token: token}, pin); err == nil {
			return pack, true
		}
		err = errors.New(strings.ReplaceAll(err.Error(), token, "***"))
	}
	h.log.Warn("pinned skill not fetched", "pin", pin.String(), "err", err)
	return pin.Refused("it could not be fetched: " + err.Error()), false
}
