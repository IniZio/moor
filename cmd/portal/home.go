package main

import (
	"context"
	"crypto/sha1" //nolint:gosec // git names blobs by SHA-1
	"errors"
	"fmt"
	"log/slog"
	"maps"
	pathpkg "path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/skillpack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
	"github.com/IniZio/moor/internal/web"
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
	fetch   func(context.Context, githome.Remote) (githome.Snapshot, error)
	// fetchSkill fetches one pin of the home's lock. pinned keeps what it gave for the pins judged since the last
	// fetch. pinMu guards pinned and is held while the fetch worker or a start judges pins.
	fetchSkill func(context.Context, githome.Remote, skillpack.Pin) (skillpack.Pack, error)
	pinMu      sync.Mutex
	pinned     map[skillpack.Pin]skillpack.Pack
	log        *slog.Logger
	// savedInMoor is set when tasks start from the specs saved in moor, so the home gives skills and AGENTS.md alone.
	savedInMoor bool
	// issueClosed reads a workaround's issue; nil lints no facts. facts are the last lint's problems, made at linted.
	issueClosed func(context.Context, string) (bool, error)
	// lintBase records and gives the commit of the first fact lint; base, the home there, is the fetch worker's.
	lintBase func(context.Context, domain.Repo, domain.Commit) (domain.Commit, error)
	base     githome.Snapshot

	mu      sync.Mutex
	changed func()
	// movedTo hear each new commit the fetch worker finds, with the snapshot.
	movedTo []func(context.Context, githome.Snapshot)
	snap    *githome.Snapshot
	kept    []heldSkills
	failure string
	closed  bool
	again   bool
	facts   []domain.SpecFile
	linted  time.Time
	working bool
	idle    chan struct{}
	ctx     context.Context
	stop    context.CancelFunc
	tasks   sync.WaitGroup
}

func newHomeRepo(cfg homeConfig, hub *githubApp, db *store.Store) *homeRepo {
	return &homeRepo{
		repo: cfg.repo, branch: cfg.branch, gitBase: cfg.gitBase, token: hub.readToken,
		fetch: githome.Fetch, fetchSkill: githome.FetchSkill, log: slog.Default(), issueClosed: hub.IssueClosed, lintBase: db.FactLintBase,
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

// refreshSoon asks for a fetch. Asks that come while one runs make one more after it, which reads the newest push. The
// channel closes once the fetch asked for has run.
func (h *homeRepo) refreshSoon() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.again = true
	if h.working || h.closed {
		return h.idle
	}
	h.working, h.idle = true, make(chan struct{})
	h.tasks.Add(1)
	go func() {
		defer h.tasks.Done()
		for h.next() {
			_ = h.refresh(h.ctx)
		}
	}()
	return h.idle
}

// next says whether a fetch is asked for, and ends the worker when none is.
func (h *homeRepo) next() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.again || h.closed {
		h.working = false
		close(h.idle)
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
	h.pinMu.Lock()
	pack, _, fetched := h.withPins(ctx, snap)
	h.pinned = fetched
	// mu is taken before pinMu is let go, so a start's newer judgment of the pins is never overwritten by this one.
	h.mu.Lock()
	h.pinMu.Unlock()
	moved := h.snap == nil || h.snap.Commit != snap.Commit
	h.remember(snap, pack)
	snap.Skills = pack
	h.snap, h.failure = &snap, ""
	changed, movedTo := h.changed, h.movedTo
	h.mu.Unlock()
	if h.lintDue(moved) {
		facts := h.lintFacts(ctx, snap)
		h.mu.Lock()
		h.facts, h.linted = facts, time.Now()
		h.mu.Unlock()
	}
	if moved {
		h.log.Info("team home fetched", "repo", h.repo, "branch", snap.Branch, "commit", domain.Commit(snap.Commit).Short())
		if changed != nil {
			changed()
		}
		for _, fn := range movedTo {
			fn(ctx, snap)
		}
	}
	return nil
}

// onMove calls fn with each new commit a fetch finds, in the fetch worker, after the ones added before it.
func (h *homeRepo) onMove(fn func(context.Context, githome.Snapshot)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.movedTo = append(h.movedTo, fn)
}

func (h *homeRepo) head() domain.Commit {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.snap == nil {
		return ""
	}
	return domain.Commit(h.snap.Commit)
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
	snap, failure, facts := h.snap, h.failure, h.facts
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
		out = append(append(files, skillsProblem(snap.Skills)...), facts...)
	}
	if problem := h.problem(snap, failure); problem != "" {
		out = append(out, domain.SpecFile{File: homeNotice, Problem: problem})
	}
	return out, nil
}

func (h *homeRepo) problem(snap *githome.Snapshot, failure string) string {
	if h.savedInMoor {
		return h.problemInMoor(snap, failure)
	}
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

// problemInMoor is problem when saved task specs are in moor: the home gives skills and AGENTS.md alone, and the
// saved tasks do not depend on it.
func (h *homeRepo) problemInMoor(snap *githome.Snapshot, failure string) string {
	const unaffected = "Saved tasks are in moor and unaffected."
	switch {
	case failure != "" && snap != nil:
		return fmt.Sprintf("The team home %s could not be fetched again: %s. The skills and AGENTS.md are those of commit %s. %s", h.repo, failure, domain.Commit(snap.Commit).Short(), unaffected)
	case failure != "":
		return fmt.Sprintf("The team home %s could not be fetched: %s. The skills and AGENTS.md from it are missing. %s", h.repo, failure, unaffected)
	case snap == nil:
		return fmt.Sprintf("The team home %s is being fetched. The skills and AGENTS.md from it are missing until then. %s", h.repo, unaffected)
	}
	return ""
}

// Unplaced judges the pins of the home commit again, so a pin whose fetch failed is tried at the next start with no
// new home commit. It keeps the result for the desk and gives the line of each pin left out.
func (h *homeRepo) Unplaced(ctx context.Context, commit domain.Commit) (string, error) {
	held, err := h.at(ctx, commit)
	if err != nil {
		return "", err
	}
	if held.home.Lock == nil {
		return "", nil
	}
	h.pinMu.Lock()
	defer h.pinMu.Unlock()
	pack, unplaced, fetched := h.withPins(ctx, held.home)
	if h.pinned == nil {
		h.pinned = map[skillpack.Pin]skillpack.Pack{}
	}
	maps.Copy(h.pinned, fetched)
	h.mu.Lock()
	h.keep(held.commit, pack)
	h.mu.Unlock()
	return strings.Join(unplaced, " "), nil
}

// withPins adds the skills the lock of the home commit pins; the lock itself grants them. Each pin fails alone,
// with its reason among the skills' problems and in unplaced. fetched holds the pins fetched, whose commits cannot
// change. The caller holds h.pinMu.
func (h *homeRepo) withPins(ctx context.Context, snap githome.Snapshot) (pack skillpack.Pack, unplaced []string, fetched map[skillpack.Pin]skillpack.Pack) {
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
		pack, ok := h.pin(ctx, snap.Skills, e.Repo, pin)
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
func (h *homeRepo) pin(ctx context.Context, home skillpack.Pack, repo domain.Repo, pin skillpack.Pin) (skillpack.Pack, bool) {
	switch held, ok := h.pinned[pin]; {
	case !skillpack.ValidName(pin.Name):
		return pin.Refused("the name is not lower case letters, digits and hyphens"), false
	case slices.Contains(home.Names, pin.Name):
		return pin.Refused(skillpack.Dir + "/" + pin.Name + " in the home has its name"), false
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

// homeEdits edits the files of a home fetched from a repository: it reads them with the app's read token and writes
// them with the token of the person signed in.
type homeEdits struct {
	home   *homeRepo
	hub    *githubApp
	people *signin.Service
	id     *github.Identity
}

// homeEditor is the editor of a home fetched from a repository, and nil for a folder or no home, which have no forge.
func homeEditor(specs homeSource, hub *githubApp, people *signin.Service, id *github.Identity) web.HomeEditor {
	h, ok := specs.(*homeRepo)
	if !ok {
		return nil
	}
	return homeEdits{home: h, hub: hub, people: people, id: id}
}

func (e homeEdits) Open(ctx context.Context, path string) (web.HomeFile, error) {
	a, err := e.hub.adapter(ctx)
	if err != nil {
		return web.HomeFile{}, err
	}
	branch := e.home.followed()
	if branch == "" {
		if branch, err = a.DefaultBranch(ctx, string(e.home.repo.Path)); err != nil {
			return web.HomeFile{}, fmt.Errorf("the default branch of the team home: %w", err)
		}
	}
	text, err := a.FileAt(ctx, string(e.home.repo.Path), domain.Commit(branch), path)
	switch {
	case err != nil:
		return web.HomeFile{}, fmt.Errorf("open %s of the team home: %w", path, err)
	case text == nil:
		return web.HomeFile{}, web.ErrNoHomeFile
	}
	return web.HomeFile{Repo: e.home.repo, Branch: branch, Path: path, Text: string(text), Blob: gitBlob(string(text))}, nil
}

// Save commits the text as the person. To the home's branch, it fetches the home again before it answers, so the
// next page read shows the change.
func (e homeEdits) Save(ctx context.Context, a domain.ForgeAccount, s web.HomeSave) (web.HomeSaved, error) {
	if e.people == nil || e.id == nil {
		return web.HomeSaved{}, domain.ErrSignedOut
	}
	token, err := e.people.TokenFor(ctx, a)
	if err != nil {
		return web.HomeSaved{}, fmt.Errorf("the token of %s: %w", a.Login, err)
	}
	f, err := e.Open(ctx, s.Path)
	if err != nil {
		return web.HomeSaved{}, err
	}
	fc := domain.FileCommit{Repo: e.home.repo, Branch: f.Branch, Path: s.Path, Text: s.Text, Message: s.Message, BaseBlob: s.Base}
	if s.PullRequest {
		fc.Branch, fc.From = personBranch(a.Login, s.Path, s.Text), f.Branch
	}
	done, err := e.id.CommitFile(ctx, token, fc)
	if err != nil {
		return web.HomeSaved{}, fmt.Errorf("save %s as %s: %w", s.Path, a.Login, err)
	}
	out := web.HomeSaved{Commit: done.Commit, Blob: done.Blob, Branch: fc.Branch}
	if !s.PullRequest {
		e.home.refreshNow(ctx)
		return out, nil
	}
	out.PullRequest, err = e.id.OpenPullRequest(ctx, token, domain.NewPullRequest{
		Repo: e.home.repo, Head: fc.Branch, Base: f.Branch, Title: s.Message, Body: "Saved from the portal's editor by @" + a.Login + ".",
	})
	if err != nil {
		return out, fmt.Errorf("open a pull request from %s: %w", fc.Branch, err)
	}
	return out, nil
}

// personBranch is the branch a pull request from the editor starts from: the person's, named for the file and text.
func personBranch(login, path, text string) string {
	stem := strings.TrimSuffix(pathpkg.Base(path), pathpkg.Ext(path))
	return "moor/" + login + "/" + stem + "-" + gitBlob(text)[:7]
}

// gitBlob is the id git gives text as a blob, which the forge answers as a file's sha.
func gitBlob(text string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(text), text)))) //nolint:gosec // git's own name for a blob
}

// refreshNow fetches the home once more and waits for that fetch, up to fetchTimeout.
func (h *homeRepo) refreshNow(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	select {
	case <-h.refreshSoon():
	case <-ctx.Done():
	}
}
