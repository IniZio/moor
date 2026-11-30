package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// boxSpecOf is what the Box of a start that wants it at once is made from.
func boxSpecOf(s wire.TaskStart) wire.BoxSpec {
	return wire.BoxSpec{Repo: s.Repo, Ref: s.Ref, Commit: s.Commit, Setup: s.Setup, Proxies: s.Proxies, BoxEnv: s.BoxEnv, Images: s.Images, Warm: s.Warm}
}

// ensureBox makes the Box of f run, checked out and set up, from what the host shows: a missing Box is made from b, a
// stopped one started. A setup line that failed for f is not run again; its failure is a *setupError.
func (r *Runner) ensureBox(ctx context.Context, j *job, f wire.Fence, b wire.BoxSpec) (wire.BoxStartReply, error) {
	var got wire.BoxStartReply
	h, _, err := r.held(ctx, f.Task)
	if err != nil {
		return got, err
	}
	switch boxState(h) {
	case Missing:
		box := Box{Fence: f, Proxies: b.Proxies, Env: b.BoxEnv, Warm: b.Warm, Note: r.upNote(j, f)}
		if b.Images != nil {
			box.Images = *b.Images
		}
		if err := r.cfg.Host.Up(ctx, box); err != nil {
			return got, fmt.Errorf("runner: up the Box of %s: %w", f.Task, err)
		}
		got.Created, got.Started = true, true
	case running:
	default:
		if got.Started, err = r.cfg.Host.StartBox(ctx, f); err != nil {
			return got, fmt.Errorf("runner: start the Box of %s: %w", f.Task, err)
		}
	}
	r.send(j, f, domain.PhaseBox)
	if got.CheckedOut, err = r.cfg.Host.Checkout(ctx, r.checkoutOf(f.Task, b.Repo, b.Ref, b.Commit)); err != nil {
		return got, fmt.Errorf("check out %s/%s: %w", b.Repo.Host, b.Repo.Path, err)
	}
	r.send(j, f, domain.NoteText(domain.PhaseCheckout, got.CheckedOut))
	return got, r.setUp(ctx, j, f, b)
}

// running is the state the host gives a running container.
const running = "running"

// boxState is the state of the task's Box as the host shows it, Missing when it has none.
func boxState(h Held) string {
	for _, p := range h.Parts {
		if p.Name == "box" {
			return p.State
		}
	}
	return Missing
}

// setupError is a setup line that failed. The Box it ran in stays up.
type setupError struct{ err error }

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

// setUp runs the repository's setup line in the Box, which says nothing and runs nothing when it has none. It notes
// the line and the tail of its output, and while it runs a note with the tail so far. A line that failed for the launch
// f gives the same failure again without running.
func (r *Runner) setUp(ctx context.Context, j *job, f wire.Fence, b wire.BoxSpec) error {
	if b.Setup == "" {
		return nil
	}
	if j.setupFailed == f {
		return j.setupFailure
	}
	r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, b.Setup))
	tail := func(output string) {
		r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, b.Setup+"\n"+output))
	}
	out, err := r.cfg.Host.Setup(ctx, Setup{Task: f.Task, Line: b.Setup}, tail)
	if err != nil {
		failed := b.Setup + "\n" + err.Error()
		err = fmt.Errorf("set up %s/%s with %s: %w", b.Repo.Host, b.Repo.Path, b.Setup, err)
		if ctx.Err() != nil {
			return err
		}
		r.send(j, f, domain.NoteText(domain.PhaseSetupFailed, failed))
		j.setupFailed, j.setupFailure = f, &setupError{err}
		return j.setupFailure
	}
	if out != "" {
		out = "\n" + out
	}
	r.send(j, f, domain.NoteText(domain.PhaseSetup, b.Setup+out))
	return nil
}

// boxStop stops the Box of a done task and keeps everything else up. A stop with an older fence than the host's, or for
// a task the host does not have, is a no-op.
func (r *Runner) boxStop(st Stream) error {
	var s wire.BoxStop
	if err := decode(st, &s); err != nil {
		return err
	}
	j := r.job(s.Task)
	j.op.Lock()
	defer j.op.Unlock()
	h, found, err := r.held(r.ctx, s.Task)
	if err != nil {
		return err
	}
	if found && !wire.Newer(h.Fence, s.Fence) {
		if err := r.cfg.Host.StopBox(r.ctx, h.Fence); err != nil {
			return fmt.Errorf("runner: stop the Box of %s: %w", s.Task, err)
		}
	}
	return reply(st, struct{}{})
}

// boxStart makes the task's Box run. With a spec, a shell command asked: each step converges, so a second start waits
// for the first and finds it done, and a failed setup line is answered, not raised. Without one it starts a stopped Box.
func (r *Runner) boxStart(st Stream) error {
	var s wire.BoxStart
	if err := decode(st, &s); err != nil {
		return err
	}
	if s.Spec != nil {
		done, err := r.boot()
		if err != nil {
			return err
		}
		defer done()
	}
	j := r.job(s.Task)
	ctx, end := r.cancellable(j)
	defer end()
	j.op.Lock()
	defer j.op.Unlock()
	if err := cutShort(ctx); err != nil {
		return err
	}
	h, found, err := r.held(ctx, s.Task)
	if err != nil {
		return err
	}
	var got wire.BoxStartReply
	if s.Spec == nil {
		got, err = r.startStopped(ctx, h, found, s.Fence)
	} else {
		got, err = r.startSpecified(ctx, j, h, found, s)
	}
	if err != nil {
		return err
	}
	return reply(st, got)
}

func (r *Runner) startStopped(ctx context.Context, h Held, found bool, f wire.Fence) (wire.BoxStartReply, error) {
	if !found || wire.Newer(h.Fence, f) {
		return wire.BoxStartReply{}, &wire.Error{Code: wire.CodeRefused, Msg: "the host has no Box of this launch"}
	}
	started, err := r.cfg.Host.StartBox(ctx, h.Fence)
	if err != nil {
		return wire.BoxStartReply{}, fmt.Errorf("runner: start the Box of %s: %w", f.Task, err)
	}
	return wire.BoxStartReply{Started: started}, nil
}

func (r *Runner) startSpecified(ctx context.Context, j *job, h Held, found bool, s wire.BoxStart) (wire.BoxStartReply, error) {
	if !found || h.Fence != s.Fence {
		return wire.BoxStartReply{}, &wire.Error{Code: wire.CodeRefused, Msg: "the host does not run this launch of the task"}
	}
	got, err := r.ensureBox(ctx, j, s.Fence, *s.Spec)
	if se := (*setupError)(nil); errors.As(err, &se) {
		got.SetupFailed, err = se.Error(), nil
	}
	if err != nil {
		return got, err
	}
	return got, r.emitParts(s.Task)
}

// cutShort is the error of an op a stop of its task cut short, nil while it may go on.
func cutShort(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("runner: a stop of the task cut the op short: %w", err)
	}
	return nil
}

// cancellable is the context of an op on the task that a stop cuts short, and the func that ends it.
func (r *Runner) cancellable(j *job) (context.Context, func()) {
	ctx, cancel := context.WithCancel(r.ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.stopping > 0 {
		cancel()
	}
	if j.cancels == nil {
		j.cancels = map[int]context.CancelFunc{}
	}
	id := j.nextOp
	j.nextOp++
	j.cancels[id] = cancel
	return ctx, func() {
		r.mu.Lock()
		delete(j.cancels, id)
		r.mu.Unlock()
		cancel()
	}
}

// stop cuts short the task's ops, and those that begin until the func it gives is called.
func (r *Runner) stop(j *job) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	j.stopping++
	for _, cancel := range j.cancels {
		cancel()
	}
	return func() {
		r.mu.Lock()
		j.stopping--
		r.mu.Unlock()
	}
}
