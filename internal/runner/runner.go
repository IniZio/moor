package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	"golang.org/x/sync/errgroup"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var (
	// ErrFatal wraps a dial error after which redialling cannot help, such as a refusal.
	ErrFatal = errors.New("runner: the portal will not take this runner")
	// ErrRelink wraps a dial error that asks for a quick redial: the portal is draining.
	ErrRelink = errors.New("runner: the portal asked for a relink")
	// ErrRevoked wraps a dial error that says a person revoked this machine. The runner then removes
	// the containers of the tasks it holds and ends.
	ErrRevoked = fmt.Errorf("runner: this host was revoked: %w", ErrFatal)
	// ErrBlocked wraps a Sessions.Type refused because the agent shows a dialog or a prompt only a person can answer.
	ErrBlocked = errors.New("runner: the agent waits for a person")
	// ErrNotReady wraps a Sessions.Type refused for now: the session is still starting, or its terminal host restarts.
	ErrNotReady = errors.New("runner: the session cannot take a line yet")
)

const (
	relinkWait  = 200 * time.Millisecond
	maxDialWait = 10 * time.Second
	// removeAllWait bounds the removal of a revoked machine's containers.
	removeAllWait = 2 * time.Minute
	// clearParallel is how many desks adoption clears the stale viewers of at once.
	clearParallel = 8
)

// SessionPart is the part name of the harness session in task.watch lines.
const SessionPart = wire.SessionPart

// Config wires a runner. Dial makes one link, already through its handshake.
type Config struct {
	Dial     func(ctx context.Context) (Link, error)
	Host     Host
	Sessions Sessions
	Build    string
	// Machine names this runner in the notes it writes.
	Machine string
	Slots   int
	// CloneURL is the clone URL of a task's repository, with {host} and {path} filled in. Empty is DefaultCloneURL.
	CloneURL string
	// Update stages the build an update names. Nil means this runner does not update itself.
	Update func(ctx context.Context, u wire.Update) (Staged, error)
	// Linked is told each time a link reaches welcome.
	Linked func()
	// GitCache is how a task start and a warm build use the mirror of their repository on this machine.
	GitCache GitCache
	// HeldDir keeps the lines held for a blocked agent, one file per task, so a restart types them still. Empty keeps
	// them in memory only.
	HeldDir string
	// PromptWait bounds how long a started session's prompt waits for term.tools. Zero is defaultPromptWait.
	PromptWait time.Duration
	// CloneWait bounds each forge clone. Zero is defaultCloneWait.
	CloneWait time.Duration
	// RestoreWait bounds the fetch of all the files of a saved session together. Zero is sessionWait.
	RestoreWait time.Duration
	// Memory reads the host's available memory in bytes. Nil reads MemAvailable from /proc/meminfo.
	Memory func() (uint64, error)
	// CPUStat reads the host's /proc/stat text. Nil reads the file. CPUEvery is how often; zero is defaultCPUEvery.
	CPUStat  func() (string, error)
	CPUEvery time.Duration
	// TailEvery is how often the log of an agent that works is read for rows to show as they come. Zero is DefaultTailEvery.
	TailEvery time.Duration
	// TurnSettle is how long a turn end waits for the log to tell the agent's last message when it has not. Zero is DefaultTurnSettle.
	TurnSettle time.Duration
	// TasksElsewhere is true when tasks run on other hosts than the runner's, as the pods of a cluster do.
	TasksElsewhere bool
	Log            *slog.Logger
}

// DefaultCloneURL clones over HTTPS, so the Box egress proxy adds the forge credential on the wire.
const DefaultCloneURL = "https://{host}/{path}.git"

// Runner serves the portal's ops for the tasks on one host.
type Runner struct {
	cfg     Config
	ctx     context.Context
	restart context.CancelCauseFunc
	// updating is set once an update swapped the build, so no start or warm build begins before the restart.
	updating atomic.Bool
	wg       sync.WaitGroup
	hub      hub
	mu       sync.Mutex
	jobs     map[string]*job
	// kept are the warm keys logged as busy on this link.
	kept map[string]bool
	cpu  cpuWindow
}

// job is what one process adds to a task the host holds. Adopt rebuilds the follower of its session, which takes the
// harness back from the session's label, and the held lines come back from HeldDir; the rest lives in this process only.
type job struct {
	task     string
	op       sync.Mutex
	watching wire.Fence
	stop     context.CancelFunc
	session  *wire.TaskWatchLine
	// held are the lines typed while the agent was blocked, in order, under typing. The next session state that is
	// not blocked types them, so moor never answers a dialog the agent shows.
	typing sync.Mutex
	held   []heldLine
	// out are the ids of the person lines that went in, so a line sent again goes in once.
	out map[string]bool
	// prompt is the task's typed prompt, whose line waits ahead of held until launch, the harness launch the session
	// shows, is listed, the last launch whose moor tools were listed.
	prompt *typedPrompt
	launch string
	listed string
	// ended is set while the session has finished, so no line waits for a launch.
	ended bool
	// reviving is set, under mu, while a revive starts a stopped desk again and has not yet started its session.
	reviving bool
	// revived is the newest revive of the launch revivedOf this process started the session of, under mu.
	revived   wire.Revived
	revivedOf wire.Fence
	// restarted is when the newest revive of launch restartedOf that started each part began, under mu.
	restarted   map[string]time.Time
	restartedOf wire.Fence
	// harness is the launcher the launch began, whose transcript reader reads what the session spent.
	harness string
	// tailing serialises the reads of the harness's log, which tail is the reader of and tailed the harness it reads,
	// asked once the host was asked for it. told are the rows last told, which a watch that opens again gets once more.
	tailing sync.Mutex
	tail    TranscriptTail
	tailed  string
	asked   bool
	told    []wire.TranscriptItem
	// turns is the count the runner adds to the session's turns, under mu.
	turns *turnCount
	// noted is the launch whose notes are in notes.
	noted wire.Fence
	notes []wire.TaskWatchLine
	// begun is the launch this process last began a start of: one the host holds that it never began, a runner before it did.
	begun wire.Fence
	// failed is a launch whose start failed in this process, and failure why: a repeat answers the same.
	failed  wire.Fence
	failure error
	// setupFailures are the launches whose setup line failed in this process, by Box, and why. The line is not run again
	// for it: a line can take an hour, and each shell command asks for the Box.
	setupFailures map[domain.BoxName]setupFail
	// checked is the last check of a saved state that came to an answer, which a repeat gets again: a failed one removed
	// the state.
	checked *warmChecked
	// cancels end the ops on the task that a stop cuts short, by id. stopping counts the stops waiting for the op lock:
	// an op that begins meanwhile is cut short at once.
	cancels  map[int]context.CancelFunc
	nextOp   int
	stopping int
	// flights are the checkouts beside the session, by repository.
	flights map[wire.Repo]*flight
	// sshs are the ssh connections carried into the task's Boxes, each with its Box, under mu. A sleep ends its Box's.
	sshs map[io.Closer]domain.BoxName
	// execs are the commands that outlived their calls, under mu: see watchedExec.
	execs map[domain.Exec]*watchedExec
	// boxWatch are the Boxes whose execs a watcher looks at, under mu: one per Box.
	boxWatch map[domain.BoxName]bool
}

func New(cfg Config) *Runner {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.CloneURL == "" {
		cfg.CloneURL = DefaultCloneURL
	}
	r := &Runner{cfg: cfg, jobs: map[string]*job{}, kept: map[string]bool{}, hub: hub{subs: map[chan wire.TaskWatchLine]struct{}{}}}
	if t, ok := cfg.Host.(NoteTeller); ok {
		t.TellNotes(r.tell)
	}
	return r
}

// Run links to the portal and serves it until ctx ends, redialling with backoff whenever the link
// drops. It returns nil when ctx ends, an ErrFatal error when the portal refuses the runner and ErrUpdated once a
// new build is in place. The task containers are never touched on the way out.
func (r *Runner) Run(ctx context.Context) error {
	ctx, r.restart = context.WithCancelCause(ctx)
	defer r.restart(nil)
	r.ctx = ctx
	defer r.wg.Wait()
	sampling, stopSampling := context.WithCancel(ctx)
	defer stopSampling()
	r.wg.Go(func() { r.sampleCPU(sampling) })
	b := backoff.NewExponentialBackOff()
	b.MaxInterval = maxDialWait
	_, err := backoff.Retry(ctx, func() (struct{}, error) { return struct{}{}, r.linkOnce(ctx) },
		backoff.WithBackOff(b), backoff.WithMaxElapsedTime(0),
		backoff.WithNotify(func(err error, next time.Duration) { r.cfg.Log.Warn("link down", "err", err, "retry_in", next) }))
	r.unwatchAll()
	if errors.Is(context.Cause(ctx), ErrUpdated) {
		return ErrUpdated
	}
	if ctx.Err() != nil || err == nil {
		return nil
	}
	if errors.Is(err, ErrRevoked) {
		err = errors.Join(err, r.removeAll(ctx))
	}
	return fmt.Errorf("runner: %w", err)
}

// removeAll takes down every task the host holds. A revoked machine's tasks are failed, so nothing
// of theirs is kept for a person to look at, and this runner is the only thing that can remove them.
func (r *Runner) removeAll(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeAllWait)
	defer cancel()
	held, err := r.list(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, h := range held {
		j := r.job(h.Fence.Task)
		j.op.Lock()
		r.unwatch(h.Fence.Task)
		if err := r.cfg.Host.Down(ctx, h.Fence); err != nil {
			errs = append(errs, fmt.Errorf("runner: down %s: %w", h.Fence.Task, err))
		}
		r.goneExecs(h.Fence.Task)
		r.forgetExecs(j)
		j.op.Unlock()
	}
	return errors.Join(errs...)
}

// linkOnce dials, re-adopts what the host holds and serves ops until the link drops. A link that
// was up and dropped is redialled at once with the backoff reset.
func (r *Runner) linkOnce(ctx context.Context) error {
	l, err := r.cfg.Dial(ctx)
	switch {
	case errors.Is(err, ErrFatal):
		return &backoff.PermanentError{Err: err}
	case errors.Is(err, ErrRelink):
		return &backoff.RetryAfterError{Duration: relinkWait}
	case err != nil:
		return err
	}
	defer func() { _ = l.Close() }()
	r.mu.Lock()
	r.kept = map[string]bool{}
	r.mu.Unlock()
	r.linked()
	if r.updateFirst(l.Update()) {
		return &backoff.PermanentError{Err: ErrUpdated}
	}
	if err := r.adopt(ctx); err != nil {
		return err
	}
	for {
		st, err := l.Accept(ctx)
		if err != nil {
			r.cfg.Log.Info("link dropped", "err", err)
			return &backoff.RetryAfterError{Duration: relinkWait}
		}
		r.wg.Go(func() { r.serve(st) })
	}
}

// adopt follows the session of every task the host holds, by label alone, and ends the viewers a
// runner before this link left in their desks. No viewer of this link exists yet, and those of the
// last one went with its streams.
func (r *Runner) adopt(ctx context.Context) error {
	held, err := r.list(ctx)
	if err != nil {
		return err
	}
	// Each clear is a Docker round trip, and the link serves nothing until all are done, so they overlap.
	var g errgroup.Group
	g.SetLimit(clearParallel)
	for _, h := range held {
		r.watch(h.Fence)
		g.Go(func() error {
			r.adoptExecs(h)
			if err := r.cfg.Sessions.ClearViewers(ctx, h.Fence.Task); err != nil {
				r.cfg.Log.Warn("clear stale viewers", "task", h.Fence.Task, "err", err)
			}
			return nil
		})
	}
	_ = g.Wait()
	r.cfg.Log.Info("linked", "tasks", len(held))
	return nil
}

func (r *Runner) job(task string) *job {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[task]
	if j == nil {
		j = &job{task: task}
		r.jobs[task] = j
	}
	return j
}

// held is the task as the host shows it, false when the host has none of its containers.
func (r *Runner) held(ctx context.Context, task string) (Held, bool, error) {
	if l, ok := r.cfg.Host.(Lookuper); ok {
		some, err := l.Lookup(ctx, task)
		if err != nil {
			return Held{}, false, fmt.Errorf("runner: %w", err)
		}
		if h, ok := heldOf(some, task); ok {
			return h, true, nil
		}
	}
	all, err := r.list(ctx)
	if err != nil {
		return Held{}, false, err
	}
	h, ok := heldOf(all, task)
	return h, ok, nil
}

func heldOf(all []Held, task string) (Held, bool) {
	for _, h := range all {
		if h.Fence.Task == task {
			return h, true
		}
	}
	return Held{}, false
}

func (r *Runner) list(ctx context.Context) ([]Held, error) {
	held, err := r.cfg.Host.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("runner: list the host's tasks: %w", err)
	}
	return held, nil
}
