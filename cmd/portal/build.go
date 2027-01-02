package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/githome"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/answer"
	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/machine"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/signin"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
	"github.com/IniZio/moor/internal/warm"
	"github.com/IniZio/moor/internal/web"
)

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

// portal is the assembled product. Answers posts a published result back to its pull request. The route that
// publishes a result calls it, and no such route is served yet.
type portal struct {
	handler  http.Handler
	answers  *answer.Service
	events   *inbound.Service
	repos    *settings.RepoList
	signIn   *signin.Service
	notifier *web.Notifier
	heldOut  *heldOut
	// sessions sweeps saved sessions, nil on a portal with no blob store.
	sessions *machine.SessionSweep
	owing    answer.Owing
	slack    *slackFront
	// cards shows proposals in their tasks' Slack threads and decides the presses of their buttons.
	cards *askCards
	shows *sync.WaitGroup
	close func()
}

// heldOutEvery is how often a replica judges the held-out runs whose tasks have ended.
const heldOutEvery = time.Minute

const deliverEvery = 10 * time.Second

// repoEvery is how often a replica fetches the repositories the App is installed on, besides the installation webhook.
const repoEvery = 5 * time.Minute

// notifyEvery is how often a replica looks for asks and ended tasks nobody was told of.
const notifyEvery = 3 * time.Second

// build assembles the portal, starts its clock, which fires the specs' schedules, and gives its handler and what
// stops the clock and closes it.
func build(ctx context.Context, cfg config) (http.Handler, func(), error) {
	p, err := assemble(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	clock, stop := context.WithCancel(ctx)
	var loops sync.WaitGroup
	loops.Go(func() { p.events.Loop(clock, wallClock{}) })
	loops.Go(func() { p.repos.Loop(clock, repoEvery) })
	if p.signIn != nil {
		loops.Go(func() { sweepSignIns(clock, p.signIn, cfg.signIn.sweepEvery) })
	}
	loops.Go(func() { p.heldOut.loop(clock, heldOutEvery) })
	loops.Go(func() { sweepDeliveries(clock, p.answers, p.owing, deliverEvery) })
	loops.Go(func() { p.slack.run(clock) })
	if p.sessions != nil {
		loops.Go(func() { sweepSessions(clock, p.sessions, cfg.sessionSweepEvery) })
	}
	return p.handler, func() { stop(); loops.Wait(); p.close() }, nil
}

// wallClock is the clock the schedules fire on.
type wallClock struct{ systemClock }

// Wait sleeps for d, and says false when ctx ends first.
func (wallClock) Wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// assemble opens the store and wires the services into the web handler. cmd is the one place that knows every adapter.
func assemble(ctx context.Context, cfg config) (*portal, error) {
	db, box, err := openStore(ctx, cfg)
	if err != nil {
		return nil, err
	}
	hub := &githubApp{blobs: cfg.blobStore}
	svc := settings.New(db, yamlParser{}, box, systemClock{}, hub)
	hub.svc = svc
	if err := settleStored(ctx, cfg, db, svc, box); err != nil {
		db.Close()
		return nil, err
	}
	repoSpecs := newRepoSpecs(cfg, db, svc, box)
	specs, read, closeHome := specSource(ctx, cfg, hub, db)
	warmCtx, stopWarm := context.WithCancel(ctx)
	warms, repos, reads := newWarmAndRepos(cfg, db, hub, specs, repoSpecs)
	taskCfg := serviceConfig(cfg, db, svc, repoSpecs, reads)
	tasks, slackCards, slackLine := withSlackCards(task.New(db, systemClock{}, taskCfg), svc, db, repos.Allowed, cfg, hub.show)
	hub.pushes = pushedTo(warms, hub.pushes)
	prepareOn(cfg, warms, db, tasks, specs, repoSpecs)
	warms.Start(warmCtx)
	closeHome = callEach(closeHome, stopWarm, warms.Wait)
	at, signIn := portalSurfaces(hub, orgSecret(svc, string(domain.NotifySlack)), db), newSignIn(cfg, db, box)
	keyboard, screenSeat, sshHere, replies := &conversation.Keyboard{}, &conversation.Keyboard{}, &conversation.SSHHere{}, conversation.NewReplies(conversation.ReplyDeps{Tasks: db, Rows: db, Messages: tasks, Failures: tasks, Replier: replier{at}, Threads: db, PublicURL: cfg.publicURL})
	var screenHands *web.ScreenHands
	rn := newRunners(ctx, cfg, db, tasks, svc, runnerSources{reports: turnTasks{tasks, replies, hub}, keyboard: keyboard, tookUp: func(ctx context.Context, ids []domain.TaskID) { screenHands.TookUp(ctx, ids) }, home: specs, warm: warms, reads: reads, git: newGitCache(cfg, db, repos), specs: repoSpecs, heads: warmForge{hub}.DefaultHead, public: hub.Public, slug: hub.Slug})
	skills, hands := newSkills(cfg, db, tasks, specs), heardHands{Hands: conversation.New(conversation.Deps{Tasks: db, Newer: db, Lines: terms{rn.control}}), at: at, show: hub.show, links: db}
	events := inbound.New(inbound.Deps{
		Store: txStore{db}, Numbers: db, Tasks: tasks, Specs: read.list, SpecsAt: read.at, NewestHome: newestHome(specs), HomeRepo: cfg.home.repo, TryHome: read.tryHome, Saved: read.versions, Allowed: repos, Settled: db, Link: links{hub}, Crons: yamlfile.Crons{}, Branches: hub, Tries: db, Callers: taskCallers{db, tasks}, RunText: runText(db), Ahead: db, Waits: tasks,
		OwnKey: tasks.OwnKey, Clock: systemClock{}, Config: taskCfg,
		Stop: hub.thenShow(rn.control.Stop, db, tasks, read.list, cfg.publicURL), Hands: hands, Seen: hands,
		Said: saidStore{db}, Known: knownBySignIn(cfg.signIn.mode), Pulls: pullHeads{hub}, People: db, Comments: comments{hub}, Threads: db, Cards: slackCards, Line: slackLine,
	})
	proxies, cards := newProxyAPI(cfg, svc, repoSpecs, db, hub, tasks, reads, boxReach{repos.Allowed, webSights(signIn)}), newAskCards(cfg, orgSecret(svc, string(domain.NotifySlack)), db, hub.show)
	held := newHeldOut(cfg, specs, read, hub, events, newAsks(cfg, db, tasks, homeProposer(specs, hub), repoSpecs, rn.control.Treeable).reaching(proxies))
	hub.people = signIn
	deps := web.Deps{
		Keyboard: keyboard, ScreenSeat: screenSeat, SSHHere: sshHere, BoxList: db, HeldBoxes: rn.control, BoxStarts: rn.control, BoxCommands: db, BoxSpecs: boxSpecs{rn.control, db, svc, proxies.reach}, BoxLines: boxSpecs{rn.control, db, svc, proxies.reach},
		Settings: svc, Links: db, RepoSpecs: repoSpecs, PromptSettings: repoSpecs, TaskSpecs: read.saved, SpecForms: taskSpecParser{}, SettingsForms: settingsForms{}, Specs: read.list, Start: tasks, Act: acts{tasks, rn.control}, Messages: tasks, NamedTasks: tasks, NamedList: db, Notes: tasks, ScreenLog: tasks, Reposts: hub.answers(db, tasks, read.list, cfg.publicURL), Tasks: db,
		Machines: rn.machines, RunnerReleases: rn.runnerReleases(), PlaceTaskOf: machine.PlaceTaskOf, Terms: terms{rn.control}, Shells: terms{rn.control}, SSH: terms{rn.control}, Screens: terms{rn.control}, Run: events, Events: readers(),
		Proxies: proxies, Blocked: blockedRequests{svc, newAsks(cfg, db, tasks, homeProposer(specs, hub), repoSpecs, rn.control.Treeable).reaching(proxies), boxSpecs{rn.control, db, svc, proxies.reach}},
		Results: newResults(cfg, db, hub.answers(db, tasks, read.list, cfg.publicURL), rn.control), TaskSpec: publishSpec(db), FileResults: keepsFiles(cfg.blobStore), TaskTokens: newTokens(cfg.secretKey), Asks: held.answering(newAsks(cfg, db, tasks, homeProposer(specs, hub), repoSpecs, rn.control.Treeable).reaching(proxies)).saving(svc).boxing(boxSpecs{rn.control, db, svc, proxies.reach}).carding(cards).knowing(repos.Allowed, func(ctx context.Context) string { return domain.AppInstallURL(hub.Slug(ctx)) }).building(warms.BuildNowFor), Boxes: boxes{rn.control, newTokens(cfg.secretKey)}, Forge: forgeClones{rn.control}, Replies: replies, Echo: replies, TaskStarts: events, Skills: skills, Repositories: warms, Repos: repos, App: hub,
		Home: homeFiles(cfg), HomeRepo: cfg.home.repo, SignIn: webSignIn(cfg, signIn, db, box), Connect: newConnect(cfg, db, box), Sights: webSights(signIn), People: webPeople(signIn, db),
		HomeEdit: homeEditor(specs, hub, signIn, cfg.signIn.identity), HomeTries: homeTries{events, db}, HeldOuts: db, HeldOut: held.onSave(), Experiments: db,
		Services: signin.NewServiceTokens(db, systemClock{}.Now), Schedules: yamlfile.Crons{}, Pauses: db, Notify: db, Announce: newAnnouncer(cfg, db, svc, tasks), Push: &pusher{db: db, box: box, subject: cmp.Or(cfg.publicURL, "https://moor.invalid"), client: cfg.pushClient},
	}
	handler, err := web.New(webConfig(ctx, cfg), deps)
	if err != nil {
		closeHome()
		db.Close()
		return nil, fmt.Errorf("build the web handler: %w", err)
	}
	decider := web.NewDecider(webConfig(ctx, cfg), deps)
	screenHands = web.NewScreenHands(webConfig(ctx, cfg), deps)
	warms.EndedWith(prepareEnds{db: db, deliver: decider.Deliver, publicURL: cfg.publicURL}.ended)
	notifier, stopNotify := startNotifier(ctx, deps, cmp.Or(cfg.notifyEvery, notifyEvery))
	return &portal{
		handler: hub.mount(rn.mount(handler), events), answers: hub.answers(db, tasks, read.list, cfg.publicURL), events: events.Answering(saidAnswers{decider}), repos: repos, signIn: signIn, notifier: notifier,
		heldOut: held, owing: db, shows: &hub.shows, slack: cards.wired(portalSlack(svc, db, repos, events), decider), cards: cards, sessions: sessionSweepOf(cfg, db, svc, slog.Default()),
		close: func() { stopNotify(); closeHome(); rn.close(); hub.shows.Wait(); db.Close() },
	}, nil
}

// webConfig is the web handler's config, as cfg gives it, ended when ctx ends.
func webConfig(ctx context.Context, cfg config) web.Config {
	return web.Config{UserHeader: cfg.userHeader, OrgName: cfg.orgName, TrustedOrigins: cfg.trustedOrigins, InternalSecret: cfg.internalSecret, ScreenKey: newTokens(cfg.secretKey).screenKey(), PublicURL: cfg.publicURL, Build: cfg.build, ReleaseURL: cfg.runnerReleaseURL, DirectSignIn: cfg.signIn.mode == signInOIDC, Poll: cfg.streamPoll, BoxWait: cfg.boxWait, Stopping: ctx.Done()}
}

// callEach is one call that calls each of fns, in order.
func callEach(fns ...func()) func() {
	return func() {
		for _, fn := range fns {
			fn()
		}
	}
}

// startNotifier tells people of asks and ended tasks every interval, until the stop it gives, which waits for a round.
func startNotifier(ctx context.Context, deps web.Deps, every time.Duration) (*web.Notifier, func()) {
	ctx, cancel := context.WithCancel(ctx)
	n, done := web.NewNotifier(deps, deps.Push), make(chan struct{})
	go func() { defer close(done); n.Run(ctx, every) }()
	return n, func() { cancel(); <-done }
}

// serviceConfig is the task service's config: the product's limits and operations, and what it reads of the settings,
// the stored keys, the repository specs and what the App's installation covers, which refuses a task that cannot run as
// it is made.
func serviceConfig(cfg config, db *store.Store, svc *settings.Service, repoSpecs *repospec.Service, reads *readSets) task.Config {
	c := withOperations(taskConfig(), cfg)
	c.Harnesses, c.Blobs, c.OwnKey, c.Watches, c.PromptForge = svc.Harnesses, cfg.blobStore, svc.CheckOwnKey, db.Watches, repoSpecs.PromptForge
	c.Admit = admitMaking(reads, makingBound)
	return c
}

// newWarmAndRepos makes the App's repository list, the warm service that builds each repository it gains, and the read
// sets, whose submodules and spec reads count only on that list and whose pins come from the home's lock file.
func newWarmAndRepos(cfg config, db *store.Store, hub *githubApp, specs homeSource, repoSpecs *repospec.Service) (*warm.Service, *settings.RepoList, *readSets) {
	var warms *warm.Service
	repos := settings.NewRepoList(hub, systemClock{}, func(added []domain.Repo) { warms.Joined(added) })
	hub.installs = repos
	warms = newWarm(cfg, db, hub, specs, repos)
	reads := newReadSets(hub, repos.Allowed, nil)
	reads.specReads = repoSpecs.Reads
	if h, ok := specs.(*homeRepo); ok {
		reads.pins = h.pinnedRepos
	}
	return warms, repos, reads
}

// openStore opens the store and the secret box, and moves people to person keys when own sign-in is on.
func openStore(ctx context.Context, cfg config) (*store.Store, *secretbox.Box, error) {
	db, err := store.OpenIn(ctx, cfg.database, cfg.databaseSchema, cmp.Or(cfg.dbMaxConns, store.DefaultMaxConns))
	if err != nil {
		return nil, nil, fmt.Errorf("open the database: %w", err)
	}
	box, err := secretbox.New(cfg.secretKey)
	switch {
	case err != nil:
		err = fmt.Errorf("secret key: %w", err)
	case cfg.signIn.mode == signInGitHub:
		err = cutoverPeople(ctx, db, cfg.signIn.owner)
	case cfg.signIn.mode == signInOIDC:
		err = movePeople(ctx, db, func(p domain.Person) (domain.Person, error) { return p.EmailCutover(), nil })
	}
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, box, nil
}

// noSpecs stands in for the organisation's home when none is configured.
type noSpecs struct{}

func (noSpecs) TaskSpecs(context.Context) ([]domain.SpecFile, error) { return nil, nil }

// specSource is the organisation's home (a repository, a folder or none), the specs tasks start from, and what ends it. The
// home's specs are imported once ever: at a repository's fetches until one pass is whole, or at boot from a folder.
func specSource(ctx context.Context, cfg config, hub *githubApp, db *store.Store) (homeSource, specReader, func()) {
	saved := taskspec.New(db, taskSpecParser{}, systemClock{})
	home, end := homeSource(noSpecs{}), func() {}
	switch {
	case cfg.home.repo.Complete():
		repo := newHomeRepo(cfg.home, hub)
		hub.pushes = repo
		repo.onMove(func(ctx context.Context, snap githome.Snapshot) {
			importHome(ctx, db, saved, snap.Files, "the home repository at "+snap.Commit)
		})
		repo.start(ctx, cfg.home.every)
		home, end = repo, repo.close
	case cfg.homeDir != "":
		files := os.DirFS(cfg.homeDir)
		importHome(ctx, db, saved, files, "the home folder")
		home = folderHome{files}
	}
	return home, specReaders(home, saved, db), end
}

// yamlParser lets the settings service read documents through the yamlfile adapter.
type yamlParser struct{}

func (yamlParser) Parse(text string) (settings.Parsed, error) {
	doc, err := yamlfile.ParseSettings([]byte(text))
	if err != nil {
		return settings.Parsed{}, asProblems(err)
	}
	return parsedOf(doc, text)
}

// Read reads a stored or seed document, which may hold secret fields.
func (yamlParser) Read(text string) (settings.Parsed, error) {
	doc, err := yamlfile.ReadSettings([]byte(text))
	if err != nil {
		return settings.Parsed{}, asProblems(err)
	}
	return parsedOf(doc, text)
}

func parsedOf(doc yamlfile.SettingsDoc, text string) (settings.Parsed, error) {
	rendered, err := doc.Render()
	if err != nil {
		return settings.Parsed{}, fmt.Errorf("render settings: %w", err)
	}
	out := settings.Parsed{Text: string(rendered), Secrets: doc.Secrets(), Dropped: doc.Dropped()}
	out.Settings = doc.Settings()
	if out.Text == "{}\n" {
		out.Text = text
		if out.Dropped != "" {
			out.Text = ""
		}
	}
	return out, nil
}

// newRepoSpecs keeps the repository specs, checked against the org settings and the portal's host, and their secret
// values sealed in box.
func newRepoSpecs(cfg config, db *store.Store, svc *settings.Service, box settings.Sealer) *repospec.Service {
	s := repospec.New(db, repoSpecParser{}, systemClock{}, svc, box, portalHost(cfg.publicURL))
	return s
}

// taskSpecParser lets the task spec service read documents through the yamlfile adapter, with a refusal as the lines a
// person reads.
type taskSpecParser struct{}

func (taskSpecParser) Parse(text string) (domain.TaskSpec, error) {
	spec, err := yamlfile.ParseTaskSpec([]byte(text))
	if err != nil {
		return domain.TaskSpec{}, asProblems(err)
	}
	return spec, nil
}

// ParseOwn reads a task's own spec through the yamlfile adapter, with its prompts as literal text.
func (taskSpecParser) ParseOwn(text string) (domain.OwnSpec, error) {
	spec, err := yamlfile.ParseOwnSpec([]byte(text))
	if err != nil {
		return domain.OwnSpec{}, asProblems(err)
	}
	return spec, nil
}

// Apply writes the saved task form onto a saved task's document through the yamlfile adapter.
func (taskSpecParser) Apply(text, name string, f domain.SpecForm) (string, error) {
	out, err := yamlfile.ApplySpecForm([]byte(text), name, f)
	if err != nil {
		return "", asProblems(err)
	}
	return string(out), nil
}

// settingsForms writes the Settings rows onto the settings document through the yamlfile adapter.
type settingsForms struct{}

func (settingsForms) General(text, agent string) (string, error) {
	out, err := yamlfile.ApplyGeneralForm([]byte(text), agent)
	if err != nil {
		return "", asProblems(err)
	}
	return string(out), nil
}

func (settingsForms) Network(text string, f domain.NetworkForm) (string, error) {
	out, err := yamlfile.ApplyNetworkForm([]byte(text), f)
	if err != nil {
		return "", asProblems(err)
	}
	return string(out), nil
}

// repoSpecParser lets the repository spec service read documents through the yamlfile adapter.
type repoSpecParser struct{}

func (repoSpecParser) Parse(text string) (domain.RepoSpec, error) {
	spec, err := yamlfile.ParseRepoSpec([]byte(text))
	if err != nil {
		return domain.RepoSpec{}, asProblems(err)
	}
	return spec, nil
}

// Read reads a stored spec, which may say secret: stored, and gives its text without that key.
func (repoSpecParser) Read(text string) (domain.RepoSpec, string, error) {
	spec, out, err := yamlfile.ReadRepoSpec([]byte(text))
	if err != nil {
		return domain.RepoSpec{}, "", asProblems(err)
	}
	return spec, string(out), nil
}

// AllowHost adds a blocked request's host or entry to a repository spec through the yamlfile adapter.
func (repoSpecParser) AllowHost(text string, host domain.HostPort, entry string) (string, error) {
	out, err := yamlfile.AllowRepoHost([]byte(text), host, entry)
	if err != nil {
		return "", asProblems(err)
	}
	return string(out), nil
}

// asProblems turns the adapter's errors into the problems a person reads. Any other error stays as it is.
func asProblems(err error) error {
	var lines yamlfile.ParseErrors
	switch {
	case errors.As(err, &lines):
		problems := make([]domain.SettingsProblem, len(lines))
		for i, l := range lines {
			problems[i] = domain.SettingsProblem{Line: l.Line, Near: l.Near, Message: plain(l.Msg), Hint: l.Hint}
		}
		return &domain.InvalidSettingsError{Problems: problems}
	case errors.Is(err, yamlfile.ErrInvalid):
		return &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Message: plain(err.Error())}}}
	}
	return err
}

// plain drops the error-wrapping prefixes the parsers add, which mean nothing to a person.
func plain(msg string) string {
	for _, prefix := range []string{"invalid file: ", "bad settings: "} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	return msg
}
