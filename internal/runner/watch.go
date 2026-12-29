package runner

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// watchBuffer is how many lines a task.watch stream may fall behind before it is closed. The portal
// reopens it and gets the levels again, so a slow watcher costs a resend, never a lost edge.
const watchBuffer = 256

// hub fans task.watch lines out to every open watch stream. During a portal deploy two replicas
// may each hold one.
type hub struct {
	mu   sync.Mutex
	subs map[chan wire.TaskWatchLine]struct{}
}

func (h *hub) sub() (<-chan wire.TaskWatchLine, func()) {
	c := make(chan wire.TaskWatchLine, watchBuffer)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() { h.drop(c) }
}

func (h *hub) drop(c chan wire.TaskWatchLine) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[c]; ok {
		delete(h.subs, c)
		close(c)
	}
}

func (h *hub) emit(l wire.TaskWatchLine) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- l:
		default:
			delete(h.subs, c)
			close(c)
		}
	}
}

// watchOp serves task.watch: the level of every part and session first, then each edge, until the
// portal closes the stream. The stream subscribes before it reads the levels, so an edge in between
// arrives twice rather than never.
func (r *Runner) watchOp(st Stream) error {
	if err := decode(st, &wire.TaskWatch{}); err != nil {
		return err
	}
	lines, unsub := r.hub.sub()
	defer unsub()
	levels, err := r.levels("")
	if err != nil {
		return err
	}
	if err := reply(st, struct{}{}); err != nil {
		return err
	}
	gone := make(chan struct{})
	go func() {
		var none struct{}
		_ = st.Recv(&none)
		close(gone)
	}()
	for _, l := range levels {
		if st.Send(l) != nil {
			return nil
		}
	}
	return r.edges(st, lines, gone)
}

func (r *Runner) edges(st Stream, lines <-chan wire.TaskWatchLine, gone <-chan struct{}) error {
	for {
		select {
		case l, ok := <-lines:
			if !ok || st.Send(l) != nil {
				return nil
			}
		case <-gone:
			return nil
		case <-r.ctx.Done():
			return nil
		}
	}
}

// levels is a line for each part the host shows, each exec watched and each session last heard, for one task or, with
// task empty, for all.
func (r *Runner) levels(task string) ([]wire.TaskWatchLine, error) {
	held, err := r.list(r.ctx)
	if err != nil {
		return nil, err
	}
	var out []wire.TaskWatchLine
	for _, h := range held {
		if task != "" && h.Fence.Task != task {
			continue
		}
		for _, p := range h.Parts {
			out = append(out, wire.TaskWatchLine{Fence: h.Fence, Part: p.Name, State: p.State})
		}
		out = append(out, r.execLevels(h.Fence.Task)...)
		out = append(out, r.jobLevels(h.Fence)...)
	}
	return out, nil
}

// jobLevels are the notes of the launch f and then its session's last line, when the runner has them.
func (r *Runner) jobLevels(f wire.Fence) []wire.TaskWatchLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[f.Task]
	if j == nil {
		return nil
	}
	var out []wire.TaskWatchLine
	if j.noted == f {
		out = append(out, j.notes...)
	}
	out = append(out, toldLevel(j, f)...)
	if j.session != nil {
		out = append(out, *j.session)
	}
	return out
}

func (r *Runner) emitParts(task string) error {
	levels, err := r.levels(task)
	if err != nil {
		return err
	}
	for _, l := range levels {
		r.hub.emit(l)
	}
	return nil
}

// watch follows the session of the launch f, replacing the follower of an older launch.
func (r *Runner) watch(f wire.Fence) {
	j := r.job(f.Task)
	r.loadHeld(j, f)
	r.meet(j)
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.stop != nil && j.watching == f {
		return
	}
	if j.stop != nil {
		j.stop()
	}
	ctx, cancel := context.WithCancel(r.ctx)
	j.watching, j.stop = f, cancel
	r.wg.Go(func() { r.follow(ctx, j, f) })
	r.wg.Go(func() { r.tailWhileWorking(ctx, j, f) })
}

// follow forwards the session's states as task.watch lines, reconnecting with backoff when the
// desk cannot be reached, until its launch is replaced or removed.
func (r *Runner) follow(ctx context.Context, j *job, f wire.Fence) {
	on := func(s SessionState) {
		if s.State == wire.SessionFinished && r.isReviving(j) {
			return
		}
		r.knowHarness(j, s.Harness)
		r.launched(j, s)
		s = r.numberTurn(j, f, r.settle(ctx, j, f.Task, s))
		l := wire.TaskWatchLine{Fence: f, Part: SessionPart, State: s.State, Code: s.Code, Turn: s.Turn, Text: s.Text}
		if s.State == wire.SessionFinished || l.TurnEnded() {
			r.tailTurnEnd(ctx, j, f)
			l.Usage = r.usage(ctx, j, f.Task)
		}
		r.mu.Lock()
		same := j.session != nil && *j.session == l
		j.session = &l
		r.mu.Unlock()
		if !same {
			r.hub.emit(l)
		}
	}
	b := backoff.NewExponentialBackOff()
	b.MaxInterval = 5 * time.Second
	_, _ = backoff.Retry(ctx, func() (struct{}, error) { return struct{}{}, r.cfg.Sessions.Watch(ctx, f.Task, on) },
		backoff.WithBackOff(b), backoff.WithMaxElapsedTime(0))
}

// settle acts on a new session state before it is told: a finished session drops its held lines, and carries its last
// line when it failed; a blocked one carries the screen's last lines; any other types the lines held while it was
// blocked.
func (r *Runner) settle(ctx context.Context, j *job, task string, s SessionState) SessionState {
	switch s.State {
	case wire.SessionFinished:
		r.dropHeld(j, task)
		if s.Code != 0 && s.Text == "" {
			s.Text = r.screenTail(ctx, task, 1)
		}
	case wire.SessionBlocked:
		s.Text = r.screenTail(ctx, task, blockedLines)
	default:
		r.typeHeld(ctx, j, task)
	}
	return s
}

// blockedLines is how many of the screen's last lines a blocked session's line carries: enough for a dialog's question
// and its choices.
const blockedLines = 12

// screenTail is the last n printed lines of the session's screen, each trimmed, or empty when it cannot be read.
func (r *Runner) screenTail(ctx context.Context, task string, n int) string {
	screen, err := r.cfg.Sessions.Screen(ctx, task, 20)
	if err != nil {
		return ""
	}
	var out []string
	for _, l := range strings.Split(screen, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out[max(0, len(out)-n):], "\n")
}

// usage is what the session spent so far, nil for a harness no reader reads or a transcript that cannot be read.
func (r *Runner) usage(ctx context.Context, j *job, task string) *wire.Usage {
	r.mu.Lock()
	harness := j.harness
	r.mu.Unlock()
	u, err := r.cfg.Host.Usage(ctx, task, harness)
	if err != nil {
		r.cfg.Log.Warn("read the session transcript", "task", task, "err", err)
	}
	if u == nil || *u == (domain.Usage{}) {
		return nil
	}
	return &wire.Usage{Steps: u.Steps, Tokens: u.Tokens, Model: u.Model}
}

// knowHarness records the task's harness, from its start or its session's label. An empty name changes nothing.
func (r *Runner) knowHarness(j *job, harness string) {
	if harness == "" {
		return
	}
	r.mu.Lock()
	j.harness = harness
	r.mu.Unlock()
}

func (r *Runner) unwatch(task string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.jobs[task]; j != nil && j.stop != nil {
		j.stop()
		j.stop, j.session = nil, nil
	}
}

func (r *Runner) unwatchAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.stop != nil {
			j.stop()
			j.stop = nil
		}
	}
}
