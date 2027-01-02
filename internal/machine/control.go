package machine

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// ControlConfig wires the control of runner links. Access gives a task's proxies the portal's address and
// their tokens, sent when the task starts, BoxEnv the variables the settings set in its Box, and DeskEnv those they
// set in its harness session on the desk, if any. Setup gives the repository's setup line for the task, empty when it
// has none. An error holds the start back to the next tick, since a start with no line would skip a setup the
// repository has, except a *RefusedStart, which fails the task with its reason. Zero Tick takes the default.
type ControlConfig struct {
	Store Store
	// Boxes, when set, reads the Boxes people hold. Without it a host holds none.
	Boxes   HeldBoxes
	Tasks   Tasks
	Clock   Clock
	Access  func(t domain.Task) wire.ProxyAccess
	BoxEnv  func(ctx context.Context, t domain.Task) []wire.EnvVar
	DeskEnv func(ctx context.Context, t domain.Task) []wire.EnvVar
	// Logins, Names and AppSlug give the git identity of a task's commits: the starter's GitHub login, the name an
	// OpenID starter's sign-in gave, and the GitHub App's slug for a task an event started. Unset, or empty, the task
	// has none, and an OpenID starter is named by their email.
	Logins  func(ctx context.Context, keys []domain.Person) (map[domain.Person]string, error)
	Names   func(ctx context.Context, keys []domain.Person) (map[domain.Person]string, error)
	AppSlug func(ctx context.Context) string
	Setup   func(ctx context.Context, t domain.Task) (string, error)
	// Admit, when set, refuses a task's start that makes no Box, before its desk starts, as Setup refuses one that does:
	// a *RefusedStart fails the task with its reason and any other error holds the start back to the next tick.
	Admit func(ctx context.Context, t domain.Task) error
	// Settings, when set, reads the settings version in force, which a start notes as the one it runs under.
	Settings func(ctx context.Context) (domain.SettingsVersion, error)
	// RepoSpec, when set, reads the newest spec of a task's settings repository, which a first start locks the version
	// of. None, a repository with no spec, or a failed read, leaves the lock without one.
	RepoSpec func(ctx context.Context, settings domain.SettingsRepo) (domain.SettingsVersion, error)
	// Home is the organisation home. Nothing here reads it: a task's stored fact tells whether it owns no repository.
	Home domain.Repo
	// TaskSpec, when set, reads the task's own spec version, which a first start locks; none leaves the lock without one,
	// and a failed read holds the start back.
	TaskSpec func(ctx context.Context, t domain.Task) (domain.SettingsVersion, error)
	// EtcHosts, when set, gives the names the spec version a task's lock names writes to its Box's /etc/hosts. A box start
	// sends them each time, as Docker writes the file again at each start.
	EtcHosts func(ctx context.Context, t domain.Task) ([]domain.EtcHost, error)
	// Images are the task images each start names to a runner that reads them, the operator's one source for them.
	Images wire.Images
	// Lock, when set, keeps the lock a task's first start makes, adding what only the portal knows, and gives the one
	// the task has. Every later start of the task then names the locked images instead of Images.
	Lock func(ctx context.Context, t domain.Task, l domain.Lock) (*domain.Lock, error)
	// Readable, when set, gives the repositories a task's Box proxy fetches with its forge credentials, whose trees a
	// first start with a tree per repository records to bring in. Unset, it records none.
	Readable func(ctx context.Context, t domain.Task) ([]domain.Repo, error)
	// Public, when set, tells whether the forge serves a repository to a fetch with no credentials.
	Public func(ctx context.Context, repo domain.Repo) (bool, error)
	// FillLock records what the runner says a start ran on; Locked names the images live tasks' locks keep.
	FillLock func(ctx context.Context, id domain.TaskID, s domain.Started) error
	// Cloned records in a task's lock the commit a forge clone checked repo out at.
	Cloned func(ctx context.Context, id domain.TaskID, repo domain.Repo, commit domain.Commit) error
	// Refused records on its task a forge clone the task's grants refuse, as a proxy records a request it refuses.
	Refused func(ctx context.Context, h domain.BlockedHit) error
	// Usage keeps what a task's session spent, as the runner read it from the harness's transcript.
	Usage func(ctx context.Context, id domain.TaskID, u domain.Usage) error
	// Transcript records the rows the runner read from the harness's log, which the task writes once each.
	Transcript func(ctx context.Context, id domain.TaskID, rows []domain.TranscriptRow) error
	Locked     func(ctx context.Context) ([]string, error)
	// Sessions, when set, saves the agent's session of an ended task off its machine before its containers go.
	Sessions *Sessions
	// Releases names the build each runner should run. Nil sends no update.
	Releases Releases
	// Warm, when set, picks each start's warm state and gives a runner that builds them its warm builds.
	Warm Warm
	// GitCache, when set, keeps the rows of each machine's git mirrors and removes those that should go.
	GitCache GitCache
	Tick     time.Duration
	// Holder is the name this replica gives itself in the machines whose links it holds.
	Holder string
	// StartsEnded, when set, reads how the tasks a task started came out: the line typed into its terminal, and whether
	// they have all ended. Unset, a task waiting for the tasks it started waits until its time runs out.
	StartsEnded func(ctx context.Context, id domain.TaskID) (line string, ended bool, err error)
	// AnswersDue, when set, types each answer a person gave while the task held no slot with send, and says how many there
	// were. An answer send failed on is due again.
	AnswersDue func(ctx context.Context, id domain.TaskID, send func(ask int64, text string) error) (int, error)
	// Typing, when set, tells whether a person is in the middle of a line in the task's terminal, which a line typed now
	// would join.
	Typing func(id domain.TaskID) bool
	// TookUp, when set, is told a machine's live tasks once this replica holds its link, whose old screen viewers went.
	TookUp func(ctx context.Context, tasks []domain.TaskID)
	// KeepEnded is how many ended tasks a machine keeps the containers of; zero takes DefaultKeepEnded.
	KeepEnded int
	// CPUFloor is the fewest free processors a host takes a new task with; nil takes DefaultCPUFloor and zero holds no
	// task for processors.
	CPUFloor *int
	// SwapFloor is the least swap, in bytes, a host keeps free while Boxes sleep on it; nil takes DefaultSwapFloor and
	// zero stops no sleeping Box for swap.
	SwapFloor *uint64
	Log       *slog.Logger
}

const defaultTick = 2 * time.Second

// DefaultKeepEnded is how many ended tasks a machine keeps when the operator sets none. A task holds three networks
// and four containers, so 90 of them took every Docker address pool and most of the memory of a host.
const DefaultKeepEnded = 20

// RefusedStart is the error of Setup for a task that must not start, which waiting would not mend.
type RefusedStart struct{ Reason string }

func (e *RefusedStart) Error() string { return e.Reason }

// Control drives the tasks on the runner links this replica holds. It keeps nothing a restart
// would lose: every decision is read again from the store on each tick.
// The links it holds are kept by machine only so that terminals and stops can reach them.
type Control struct {
	cfg   ControlConfig
	mu    sync.Mutex
	links map[domain.RunnerID]*holding
	// used is when this replica last wrote each held Box's use.
	used map[domain.TaskID]time.Time
}

func NewControl(cfg ControlConfig) *Control {
	if cfg.Tick == 0 {
		cfg.Tick = defaultTick
	}
	if cfg.KeepEnded == 0 {
		cfg.KeepEnded = DefaultKeepEnded
	}
	if cfg.CPUFloor == nil {
		cfg.CPUFloor = new(DefaultCPUFloor)
	}
	if cfg.SwapFloor == nil {
		cfg.SwapFloor = new(uint64(DefaultSwapFloor))
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	return &Control{cfg: cfg, links: map[domain.RunnerID]*holding{}}
}

// hold names h as the machine's link on this replica until the returned func lets it go.
func (c *Control) hold(h *holding) func() {
	c.mu.Lock()
	c.links[h.id] = h
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.links[h.id] == h {
			delete(c.links, h.id)
		}
	}
}

// held is the machine's link if this replica holds it.
func (c *Control) held(id domain.RunnerID) (*holding, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.links[id]
	return h, ok
}

// holding is one link this replica holds, from its handshake to its end.
type holding struct {
	c     *Control
	id    domain.RunnerID
	gen   int64
	peer  Peer
	link  Link
	slots int
	// proto is the protocol the runner says it speaks, which decides what a start may carry.
	proto int
	log   *slog.Logger

	wg       sync.WaitGroup
	mu       sync.Mutex
	starting map[domain.TaskID]bool
	// takes keeps one take of the Boxes' queued tasks at a time, the tick's or a start's.
	takes sync.Mutex
	// settling holds each held Box a make or a delete is under way for on this link.
	settling map[domain.TaskID]bool
	// looked holds each command of a held Box the runner told this link of when asked. Only the tick reads it.
	looked map[domain.BoxExec]bool
	// saves holds each launch whose session save began on this link, true while it runs.
	sessionSaves map[wire.Fence]bool
	sessions     map[domain.TaskID]wire.TaskWatchLine
	// updateDue is when a refused update is offered again; zero while an offer is out or none was refused.
	updateDue time.Time
	warming   atomic.Bool
	// tidying is set while a pass drops warm states. noRemove is set once the runner refused the op as unknown, and
	// sweptAt is when the machine was last asked to clear what dead builds left. Only the tick reads it.
	tidying  atomic.Bool
	noRemove atomic.Bool
	sweptAt  time.Time
	// users names the task containers the runner listed last, and busy the warm keys it kept while busyUsers were up.
	users, busyUsers string
	busy             []string
	// picked counts, per warm key, the starts under way on this link that chose it. No tidy removes such a key, since
	// the runner sees no container of it until the start makes one.
	picked map[string]int
	// boxes holds, per Box, the lock a Box stop and a steer's Box start take, so a tick never stops a Box a steer is
	// starting. noBox is set once the runner refused a Box op as unknown. listed is the tasks the runner listed last,
	// whose running Boxes the slot count reads; only the tick reads it.
	boxes    map[boxKey]*sync.Mutex
	noBox    atomic.Bool
	boxCalls map[boxKey]*boxCall
	// setups is how the setup of each Box's current run went, from the start that ran it until the Box starts again.
	setups map[boxKey]*wire.BoxSetup
	listed []wire.ListedTask
	// downRead is, for each task whose Box the runner listed down, the run whose rows the tick read for it. Only the tick reads it.
	downRead map[domain.TaskID]int64
	// kept is what this link stored of its room last, under room.mu.
	kept roomKept
	room boxRoom
	// gitTidying is set while a git mirror tidy runs, noGitCache once the runner refused its ops as unknown, and
	// gitTidiedAt is when the last tidy began. Only the tick reads gitTidiedAt.
	gitTidying  atomic.Bool
	noGitCache  atomic.Bool
	gitTidiedAt time.Time
	// noReport is set once the runner refused runner.report as unknown; its host's memory and processors are not read on this link.
	noReport atomic.Bool
}

// Serve drives the machine's tasks over l until the link ends, ctx ends, or a newer link, a
// disconnect or a revoke takes the link's generation. It closes l on the way out.
func (c *Control) Serve(ctx context.Context, p Peer, l Link) error {
	id, gen := p.ID, p.Gen
	ctx, cancel := context.WithCancel(ctx)
	h := &holding{c: c, id: id, gen: gen, peer: p, link: l, log: c.cfg.Log.With("machine", id, "gen", gen), starting: map[domain.TaskID]bool{}}
	defer func() {
		cancel()
		_ = l.Close()
		h.wg.Wait()
	}()
	var st wire.RunnerStatusReply
	if err := call(ctx, l, wire.KindRunnerStatus, wire.RunnerStatus{}, &st); err != nil {
		return err
	}
	h.slots, h.proto = st.Slots, st.Proto
	h.noteLayout(ctx)
	h.noteSlots(ctx)
	defer c.hold(h)()
	h.wg.Go(func() { h.tookUp(ctx) })
	h.wg.Go(func() { h.watch(ctx) })
	h.wg.Go(func() { h.offerOnLink(ctx, p) })
	tick := time.NewTicker(c.cfg.Tick)
	defer tick.Stop()
	for h.tick(ctx) {
		select {
		case <-l.Done():
			h.commandsLost(context.WithoutCancel(ctx))
			return nil
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
	return nil
}

func (h *holding) tookUp(ctx context.Context) {
	if h.c.cfg.TookUp == nil {
		return
	}
	ts, err := h.c.cfg.Store.TasksOn(ctx, h.id)
	if err != nil {
		h.log.Warn("tasks of a link taken up", "err", err)
		return
	}
	ids := make([]domain.TaskID, len(ts))
	for i, t := range ts {
		ids[i] = t.ID
	}
	h.c.cfg.TookUp(ctx, ids)
}

// tick keeps the link only while its generation is the newest, then settles what the runner holds, types again any
// line a wake owes, and offers it waiting tasks. A store error skips the tick and keeps the link.
func (h *holding) tick(ctx context.Context) bool {
	ok, err := h.c.cfg.Store.Heard(ctx, h.id, h.gen, h.c.cfg.Clock.Now())
	switch {
	case err != nil:
		h.log.Warn("heard not recorded", "err", err)
		return true
	case !ok:
		h.log.Info("link ended: a newer link, a disconnect or a revoke took it")
		return false
	}
	if err := h.reconcile(ctx); err != nil {
		h.log.Warn("reconcile", "err", err)
	}
	h.retypeWakeLines(ctx)
	if err := h.place(ctx); err != nil {
		h.log.Warn("place", "err", err)
	}
	h.retryUpdate(ctx)
	if err := h.reviews(ctx); err != nil {
		h.log.Warn("review", "err", err)
	}
	if err := h.warmBuild(ctx); err != nil {
		h.log.Warn("warm build", "err", err)
	}
	if err := h.tidyWarm(ctx); err != nil {
		h.log.Warn("warm tidy", "err", err)
	}
	h.tidyGitCache(ctx)
	h.resumeSaves(ctx)
	return true
}

// replyWait bounds each runner reply a tick waits on, under domain.LinkFresh, so one hung op never shows the machine offline.
const replyWait = 10 * time.Second

// tickCall is call with replyWait as its deadline, for a call the tick waits on.
func tickCall(ctx context.Context, l Link, op wire.Kind, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, replyWait)
	defer cancel()
	return call(ctx, l, op, body, out)
}

func call(ctx context.Context, l Link, op wire.Kind, body, out any) error {
	st, err := l.Open(ctx, op, body, out)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	_ = st.Close()
	return nil
}
