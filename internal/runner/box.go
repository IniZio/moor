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
	return wire.BoxSpec{Repo: s.Repo, Ref: s.Ref, Commit: s.Commit, Setup: s.Setup, Proxies: s.Proxies, BoxEnv: s.BoxEnv, Images: s.Images, Warm: s.Warm, EtcHosts: s.EtcHosts}
}

// ensureBox makes the named Box of f run, checked out and set up, from what the host shows: a missing Box is made from b,
// a stopped one started. A fresh Box is made from the Box image alone and set up with nothing. A setup line that failed
// for f in this Box is not run again; its failure is a *setupError.
func (r *Runner) ensureBox(ctx context.Context, j *job, f wire.Fence, name domain.BoxName, b wire.BoxSpec, fresh bool) (wire.BoxStartReply, error) {
	got, err := r.runBox(ctx, j, f, name, b, fresh)
	if err != nil {
		return got, err
	}
	filled, err := r.fillBox(ctx, j, f, name, b, fresh)
	got.CheckedOut, got.Commit, got.PutBack = filled.CheckedOut, filled.Commit, filled.PutBack
	return got, err
}

// fillBox checks the repository out in the running Box and sets it up, and says what each step did.
func (r *Runner) fillBox(ctx context.Context, j *job, f wire.Fence, name domain.BoxName, b wire.BoxSpec, fresh bool) (wire.BoxStartReply, error) {
	var got wire.BoxStartReply
	r.send(j, f, domain.PhaseBox)
	if b.Repo == (wire.Repo{}) {
		return got, nil
	}
	dir := b.Dir
	co, joined, err := r.joinFlight(ctx, j, f, b.Repo, dir)
	if err != nil {
		return got, err
	}
	if !joined {
		c := r.checkoutOf(f.Task, b.Repo, b.Ref, b.Commit)
		c.Box, c.Dir = asField(name), dir
		if co, err = r.cfg.Host.Checkout(ctx, c); err != nil {
			return got, fmt.Errorf("check out %s/%s: %w", b.Repo.Host, b.Repo.Path, err)
		}
		r.send(j, f, domain.NoteText(domain.PhaseCheckout, domain.CheckoutDetail(dir, co.What)))
	}
	got.CheckedOut, got.Commit = co.What, co.Head
	if fresh {
		return got, nil
	}
	got.PutBack, err = r.setUp(ctx, j, f, f.Task, name, b)
	return got, err
}

// runBox makes the Box when the host has none, starts it when stopped, and brings up one that runs or was only created.
// A start with a spec is one the portal never saw end, so a Box it finds running or created may be one a runner restart
// cut midway, and Up converges it to what a whole start leaves.
func (r *Runner) runBox(ctx context.Context, j *job, f wire.Fence, name domain.BoxName, b wire.BoxSpec, fresh bool) (wire.BoxStartReply, error) {
	var got wire.BoxStartReply
	h, _, err := r.held(ctx, f.Task)
	if err != nil {
		return got, err
	}
	switch state := boxState(h, name); state {
	case Missing, created, running:
		box := Box{Fence: f, Name: asField(name), Fresh: fresh, Proxies: b.Proxies, Env: b.BoxEnv, Warm: b.Warm, EtcHosts: b.EtcHosts, Save: b.Save, Note: r.upNote(j, f)}
		if fresh {
			box.Warm = nil
		}
		if b.Images != nil {
			box.Images = *b.Images
		}
		if err := r.cfg.Host.Up(ctx, box); err != nil {
			return got, fmt.Errorf("runner: up the Box of %s: %w", f.Task, err)
		}
		got.Created, got.Started = state != running, state != running
	default:
		started, err := r.cfg.Host.StartBox(ctx, f, name, b.EtcHosts, r.upNote(j, f))
		if err != nil {
			return got, fmt.Errorf("runner: start Box %s of %s: %w", name, f.Task, err)
		}
		got.Started, got.Woke = started == domain.BoxStartedFromStop, started == domain.BoxWokeFromSleep
	}
	return got, nil
}

// running, created and paused are the states the host gives a running container, a made one never started, and a sleeping Box.
const (
	running = "running"
	created = "created"
	paused  = "paused"
)

// asField is the name as the port's structs carry it: empty for MainBox, as the rows and link messages do.
func asField(name domain.BoxName) domain.BoxName { return domain.BoxName(name.Field()) }

// boxState is the state of the task's named Box as the host shows it, Missing when it has none.
func boxState(h Held, name domain.BoxName) string {
	for _, p := range h.Parts {
		if p.Name == name.Part() {
			return p.State
		}
	}
	return Missing
}

type setupFail struct {
	fence wire.Fence
	err   error
}

// setupError is a setup line that failed. The Box it ran in stays up.
type setupError struct{ err error }

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

// setUp runs the repository's setup line in the Box, which says nothing and runs nothing when it has none. It notes
// the line and the tail of its output, and while it runs a note with the tail so far. A line that failed for the launch
// f in the Box gives the same failure again without running. It gives the line that names the files put back. The Box
// is the one named of the task on, which is f's own but for a launch in a held Box, and the work tree b.Dir.
func (r *Runner) setUp(ctx context.Context, j *job, f wire.Fence, on string, name domain.BoxName, b wire.BoxSpec) (string, error) {
	dir := b.Dir
	if b.Setup == "" {
		return "", nil
	}
	if failed := j.setupFailures[name]; failed.fence == f {
		return "", failed.err
	}
	r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, b.Setup))
	tail := func(output string) {
		r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, b.Setup+"\n"+output))
	}
	done, err := r.cfg.Host.Setup(ctx, Setup{Task: on, Box: asField(name), Line: b.Setup, Dir: dir, Clean: b.Save}, tail)
	if err != nil {
		failed := b.Setup + "\n" + err.Error()
		err = fmt.Errorf("set up %s/%s with %s: %w", b.Repo.Host, b.Repo.Path, b.Setup, err)
		if ctx.Err() != nil {
			return "", err
		}
		r.send(j, f, domain.NoteText(domain.PhaseSetupFailed, failed))
		if j.setupFailures == nil {
			j.setupFailures = map[domain.BoxName]setupFail{}
		}
		j.setupFailures[name] = setupFail{f, &setupError{err}}
		return "", j.setupFailures[name].err
	}
	note := b.Setup
	for _, s := range []string{done.PutBack, done.Output} {
		if s != "" {
			note += "\n" + s
		}
	}
	r.send(j, f, domain.NoteText(domain.PhaseSetup, note))
	return done.PutBack, nil
}

// boxStop stops one Box of a task, or with no name every Box of it, and keeps everything else up. A stop with an older
// fence than the host's, or for a task or a Box the host does not have, is a no-op.
func (r *Runner) boxStop(st Stream) error {
	var s wire.BoxStop
	if err := decode(st, &s); err != nil {
		return err
	}
	var only domain.BoxName
	if s.Name != "" {
		var err error
		if only, err = parseBox(s.Name); err != nil {
			return err
		}
	}
	return r.stopBoxes(st, s, only)
}

func (r *Runner) stopBoxes(st Stream, s wire.BoxStop, only domain.BoxName) error {
	j := r.job(s.Task)
	j.op.Lock()
	defer j.op.Unlock()
	h, found, err := r.held(r.ctx, s.Task)
	if err != nil {
		return err
	}
	if found && !wire.Newer(h.Fence, s.Fence) {
		for _, name := range boxesOf(h, only) {
			if err := r.cfg.Host.StopBox(r.ctx, h.Fence, name); err != nil {
				return fmt.Errorf("runner: stop Box %s of %s: %w", name, s.Task, err)
			}
			r.goneExecs(s.Task, name)
		}
	}
	return reply(st, struct{}{})
}

// boxSleep puts one Box of a task to sleep, or with no name every Box of it that runs, and leaves a stopped one. An older
// fence or an unknown task is a no-op. Unlike boxStop it ends no command's record: the processes are all still there.
func (r *Runner) boxSleep(st Stream) error {
	var s wire.BoxSleep
	if err := decode(st, &s); err != nil {
		return err
	}
	var only domain.BoxName
	if s.Name != "" {
		var err error
		if only, err = parseBox(s.Name); err != nil {
			return err
		}
	}
	j := r.job(s.Task)
	j.op.Lock()
	defer j.op.Unlock()
	h, found, err := r.held(r.ctx, s.Task)
	if err != nil {
		return err
	}
	var slept wire.BoxSleepReply
	if found && !wire.Newer(h.Fence, s.Fence) {
		if slept.Boxes, err = r.sleepEach(h, only); err != nil {
			return err
		}
	}
	return reply(st, slept)
}

func (r *Runner) sleepEach(h Held, only domain.BoxName) ([]wire.BoxSlept, error) {
	var out []wire.BoxSlept
	for _, name := range boxesOf(h, only) {
		if state := boxState(h, name); state != running && state != paused {
			continue
		}
		held, err := r.cfg.Host.SleepBox(r.ctx, h.Fence, name)
		if err != nil {
			return nil, fmt.Errorf("runner: sleep Box %s of %s: %w", name, h.Fence.Task, err)
		}
		out = append(out, wire.BoxSlept{Name: name.Field(), Memory: held.Memory, Swap: held.Swap})
	}
	return out, nil
}

func boxesOf(h Held, only domain.BoxName) []domain.BoxName {
	var out []domain.BoxName
	for _, p := range h.Parts {
		if name, isBox := domain.BoxOfPart(p.Name); isBox && (only == "" || name == only) {
			out = append(out, name)
		}
	}
	return out
}

func parseBox(field string) (domain.BoxName, error) {
	name, err := domain.ParseBoxName(field)
	if err != nil {
		return "", &wire.Error{Code: wire.CodeBadRequest, Msg: err.Error()}
	}
	return name, nil
}

// boxStart makes one of the task's Boxes run, main when the message names none. With a spec, a shell command asked: each
// step converges, so a second start waits for the first and finds it done, and a failed setup line is answered, not
// raised. Without one it starts a stopped Box.
func (r *Runner) boxStart(st Stream) error {
	var s wire.BoxStart
	if err := decode(st, &s); err != nil {
		return err
	}
	name, err := parseBox(s.Name)
	if err != nil {
		return err
	}
	if s.Spec != nil {
		if err := r.boot(); err != nil {
			return err
		}
	}
	j := r.job(s.Task)
	ctx, end := r.cancellable(j)
	defer end()
	j.op.Lock()
	defer j.op.Unlock()
	if err := cutShort(ctx); err != nil {
		return err
	}
	var v hostView
	if v.h, v.found, err = r.held(ctx, s.Task); err != nil {
		return err
	}
	var got wire.BoxStartReply
	if s.Spec == nil {
		got, err = r.startStopped(ctx, j, v, s.Fence, name, s.EtcHosts)
	} else {
		got, err = r.startSpecified(ctx, j, v, s, name)
	}
	if err != nil {
		return err
	}
	return reply(st, got)
}

type hostView struct {
	h     Held
	found bool
}

func (r *Runner) startStopped(ctx context.Context, j *job, v hostView, f wire.Fence, name domain.BoxName, hosts []wire.EtcHost) (wire.BoxStartReply, error) {
	h := v.h
	if !v.found || wire.Newer(h.Fence, f) {
		return wire.BoxStartReply{}, &wire.Error{Code: wire.CodeRefused, Msg: "the host has no Box of this launch"}
	}
	if name != domain.MainBox && boxState(h, name) == Missing {
		return wire.BoxStartReply{}, &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("the host has no Box %s of this launch", name)}
	}
	started, err := r.cfg.Host.StartBox(ctx, h.Fence, name, hosts, r.upNote(j, f))
	if err != nil {
		return wire.BoxStartReply{}, fmt.Errorf("runner: start Box %s of %s: %w", name, f.Task, err)
	}
	return wire.BoxStartReply{Started: started == domain.BoxStartedFromStop, Woke: started == domain.BoxWokeFromSleep}, nil
}

func (r *Runner) startSpecified(ctx context.Context, j *job, v hostView, s wire.BoxStart, name domain.BoxName) (wire.BoxStartReply, error) {
	if !v.found || v.h.Fence != s.Fence {
		return wire.BoxStartReply{}, &wire.Error{Code: wire.CodeRefused, Msg: wire.NoLaunch}
	}
	spec := *s.Spec
	spec.EtcHosts = s.EtcHosts
	var got wire.BoxStartReply
	var err error
	if s.In != nil {
		got.Started, err = r.setUpIn(ctx, j, s.Fence, s.In.Task, spec)
	} else {
		got, err = r.ensureBox(ctx, j, s.Fence, name, spec, s.Fresh)
	}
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
