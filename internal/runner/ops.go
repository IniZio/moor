package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// errBadRequest marks a request body the runner could not read.
var errBadRequest = errors.New("runner: unreadable request")

type handler func(r *Runner, st Stream) error

// ops are the portal's ops this runner serves. Any other op is answered with unknown_op.
var ops = map[wire.Kind]handler{
	wire.KindTaskStart:    (*Runner).start,
	wire.KindTaskStop:     (*Runner).stopTask,
	wire.KindBoxStop:      (*Runner).boxStop,
	wire.KindBoxStart:     (*Runner).boxStart,
	wire.KindTaskRelease:  (*Runner).release,
	wire.KindTaskList:     (*Runner).listOp,
	wire.KindTaskWatch:    (*Runner).watchOp,
	wire.KindRunnerStatus: (*Runner).status,
	wire.KindTermAttach:   (*Runner).termAttach,
	wire.KindTermRead:     (*Runner).termRead,
	wire.KindTermSend:     (*Runner).termSend,
	wire.KindUpdate:       (*Runner).update,
	wire.KindImages:       (*Runner).prefetch,
	wire.KindWarmBuild:    (*Runner).warmBuild,
	wire.KindWarmRemove:   (*Runner).warmRemove,
}

// serve runs one op. Ops run on the runner's context, not the link's: a link that drops mid-op
// leaves the op to finish, so the portal's repeat joins it rather than finding it cut short.
func (r *Runner) serve(st Stream) {
	defer func() { _ = st.Close() }()
	h, ok := ops[st.Op()]
	if !ok {
		_ = st.Fail(&wire.Error{Code: wire.CodeUnknownOp, Msg: string(st.Op())})
		return
	}
	if err := h(r, st); err != nil {
		r.cfg.Log.Warn("op failed", "op", st.Op(), "err", err)
		_ = st.Fail(asWire(err))
	}
}

func asWire(err error) *wire.Error {
	var we *wire.Error
	switch {
	case errors.As(err, &we):
		return we
	case errors.Is(err, errBadRequest):
		return &wire.Error{Code: wire.CodeBadRequest, Msg: err.Error()}
	case errors.Is(err, context.Canceled):
		return &wire.Error{Code: wire.CodeCancelled, Msg: err.Error()}
	}
	return &wire.Error{Code: wire.CodeInternal, Msg: err.Error()}
}

func reply(st Stream, body any) error {
	if err := st.Reply(body); err != nil {
		return fmt.Errorf("runner: reply to %s: %w", st.Op(), err)
	}
	return nil
}

func decode(st Stream, v any) error {
	if err := st.Decode(v); err != nil {
		return errors.Join(errBadRequest, err)
	}
	return nil
}

// prefetch pulls the images the portal names, then answers with the Box image's content. A start never waits on it, except
// for an image it needs that is still being pulled. A failed pull is only logged: the start that needs the image pulls
// it again and fails with the reason. Once the pull succeeds the images of older releases that no container uses are
// removed, so a machine's disk does not fill with them.
func (r *Runner) prefetch(st Stream) error {
	var im wire.Images
	if err := decode(st, &im); err != nil {
		return err
	}
	pulled := r.cfg.Host.Pull(r.ctx, im)
	if pulled != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("pull the portal's images", "err", pulled)
	}
	box, err := r.cfg.Host.BoxContent(r.ctx, im)
	if err != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("read the Box image's content", "err", err)
	}
	if pulled == nil {
		r.wg.Go(func() { r.removeOld(im) })
	}
	return reply(st, wire.ImagesReply{Box: box})
}

func (r *Runner) removeOld(im wire.Images) {
	removed, err := r.cfg.Host.RemoveOldImages(r.ctx, im)
	for _, x := range removed {
		r.cfg.Log.Info("removed an old task image", "image", x.Image, "size", x.Size)
	}
	if err != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("remove old task images", "err", err)
	}
}

// start brings the task's parts up and its session live. An equal fence joins: the parts are
// already up, so Up changes nothing and the live session is kept. A newer fence replaces what
// differs. An older fence, or a fence the host has a newer launch for, is refused. A start that failed is not tried again:
// a repeat of its fence answers the same failure, as the portal has failed the task.
func (r *Runner) start(st Stream) error {
	var s wire.TaskStart
	if err := decode(st, &s); err != nil {
		return err
	}
	done, err := r.boot()
	if err != nil {
		return err
	}
	defer done()
	j := r.job(s.Task)
	j.op.Lock()
	defer j.op.Unlock()
	resumed, err := r.admit(j, s.Fence)
	if err != nil {
		return err
	}
	if j.failed == s.Fence {
		return j.failure
	}
	if err := r.bringUp(j, s, resumed); err != nil {
		if !errors.Is(err, context.Canceled) {
			j.failed, j.failure = s.Fence, err
		}
		return err
	}
	return reply(st, struct{}{})
}

func (r *Runner) bringUp(j *job, s wire.TaskStart, resumed bool) error {
	if err := r.up(j, s, resumed); err != nil {
		return err
	}
	checkedOut, err := r.cfg.Host.Checkout(r.ctx, r.checkoutOf(s))
	if err != nil {
		return fmt.Errorf("check out %s/%s: %w", s.Repo.Host, s.Repo.Path, err)
	}
	r.noteCheckout(j, s.Fence, checkedOut)
	setUp, err := r.setUp(j, s.Fence, s)
	if err != nil {
		return err
	}
	if err := r.cfg.Sessions.Start(r.ctx, s); err != nil {
		return fmt.Errorf("runner: start the session of %s: %w", s.Task, err)
	}
	r.watch(s.Fence)
	r.note(j, s.Fence, checkedOut, setUp)
	return r.emitParts(s.Task)
}

// admit refuses a launch older than the one the host runs, and says whether a runner before this one began this launch.
func (r *Runner) admit(j *job, f wire.Fence) (resumed bool, err error) {
	h, ok, err := r.held(r.ctx, f.Task)
	if err != nil {
		return false, err
	}
	v := wire.Start
	if ok {
		v = wire.Admit(&h.Fence, f)
	}
	if v == wire.Refuse {
		return false, &wire.Error{Code: wire.CodeRefused, Msg: "the host runs a newer launch of this task"}
	}
	return r.begin(j, f) && v == wire.Join, nil
}

func (r *Runner) up(j *job, s wire.TaskStart, resumed bool) error {
	box := Box{Fence: s.Fence, Proxies: s.Proxies, Env: s.BoxEnv, Warm: s.Warm, Note: r.upNote(j, s.Fence)}
	if s.Images != nil {
		box.Images = *s.Images
	}
	if err := r.cfg.Host.Up(r.ctx, box); err != nil {
		return fmt.Errorf("runner: up %s: %w", s.Task, err)
	}
	if !resumed {
		return nil
	}
	return r.resume(j, s.Fence)
}

func (r *Runner) begin(j *job, f wire.Fence) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	first := j.begun != f
	j.begun = f
	return first
}

// maxResumes bounds the restarts a start is carried on after, so a runner that dies on a start does not loop on it.
const maxResumes = 1

// resume carries on a start an earlier runner began, which the host's checkout and setup line join, and says so.
func (r *Runner) resume(j *job, f wire.Fence) error {
	n, err := r.cfg.Host.Resumed(r.ctx, f)
	if err != nil {
		return fmt.Errorf("runner: count the resumed starts of %s: %w", f.Task, err)
	}
	if n > maxResumes {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the runner restarted twice while the task was starting, so its start is not carried on again"}
	}
	r.send(j, f, domain.NoteText(domain.PhaseResumed, "the runner restarted while the task was starting; it carried on from what the Box held"))
	return nil
}

// setUp runs the repository's setup line in the Box, which says nothing and runs nothing when it has none. It gives
// the line and the tail of its output as a note's detail, and while it runs a note with the tail so far.
func (r *Runner) setUp(j *job, f wire.Fence, s wire.TaskStart) (string, error) {
	if s.Setup == "" {
		return "", nil
	}
	r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, s.Setup))
	tail := func(output string) {
		r.send(j, f, domain.NoteText(domain.PhaseSetupRunning, s.Setup+"\n"+output))
	}
	out, err := r.cfg.Host.Setup(r.ctx, Setup{Task: s.Task, Line: s.Setup}, tail)
	if err != nil {
		return "", fmt.Errorf("set up %s/%s with %s: %w", s.Repo.Host, s.Repo.Path, s.Setup, err)
	}
	if out == "" {
		return s.Setup, nil
	}
	return s.Setup + "\n" + out, nil
}

// checkoutOf is what the task's Box checks out: the event's ref and commit, or with none the default branch.
func (r *Runner) checkoutOf(s wire.TaskStart) Checkout {
	return Checkout{Task: s.Task, URL: r.cloneURL(s.Repo), Host: s.Repo.Host, Ref: s.Ref, Commit: s.Commit}
}

func (r *Runner) cloneURL(repo wire.Repo) string {
	return strings.NewReplacer("{host}", repo.Host, "{path}", repo.Path).Replace(r.cfg.CloneURL)
}

// warmBuild answers once the warm state is ready. On the runner's context, a link that drops leaves it to finish. An
// update waits for it as for a boot.
func (r *Runner) warmBuild(st Stream) error {
	var b wire.WarmBuild
	if err := decode(st, &b); err != nil {
		return err
	}
	done, err := r.boot()
	if err != nil {
		return err
	}
	defer done()
	ctx := r.ctx
	if b.BudgetSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(b.BudgetSeconds)*time.Second)
		defer cancel()
	}
	ws, err := r.cfg.Host.BuildWarm(ctx, WarmBuild{WarmBuild: b, URL: r.cloneURL(b.Repo)})
	if err != nil {
		return fmt.Errorf("build the warm state of %s/%s: %w", b.Repo.Host, b.Repo.Path, err)
	}
	return reply(st, wire.WarmBuildReply{State: ws})
}

// warmRemove removes the warm states the portal names, and what a build that died left, and logs each removal with the
// size of its image and its volume. A Box that still runs from a state keeps it, and the answer names it.
func (r *Runner) warmRemove(st Stream) error {
	var b wire.WarmRemove
	if err := decode(st, &b); err != nil {
		return err
	}
	got, err := r.cfg.Host.RemoveWarm(r.ctx, b.Keys)
	for _, g := range got.Gone {
		r.cfg.Log.Info("removed a warm state", "key", g.Key[:min(12, len(g.Key))], "image", g.Image, "image_bytes", g.ImageBytes, "volume", g.Volume, "volume_bytes", g.VolumeBytes)
	}
	for _, key := range r.newlyKept(b.Keys, got.Busy) {
		r.cfg.Log.Info("kept a warm state a Box still runs from", "key", key[:min(12, len(key))])
	}
	for _, left := range got.Leftovers {
		r.cfg.Log.Info("removed what a warm build left", "object", left)
	}
	if err != nil {
		return fmt.Errorf("remove warm states: %w", err)
	}
	return reply(st, got)
}

// newlyKept are the busy keys not yet logged on this link. A key asked about and not busy is forgotten, so it is logged
// again should a Box use it once more.
func (r *Runner) newlyKept(asked, busy []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, key := range asked {
		switch {
		case !slices.Contains(busy, key):
			delete(r.kept, key)
		case !r.kept[key]:
			r.kept[key] = true
			out = append(out, key)
		}
	}
	return out
}

// stopTask removes the task's containers. A stop with an older fence than the host's is a no-op,
// and so is a stop for a task the host does not have.
func (r *Runner) stopTask(st Stream) error {
	var s wire.TaskStop
	if err := decode(st, &s); err != nil {
		return err
	}
	return r.down(st, s.Task, func(h Held) bool { return !wire.Newer(h.Fence, s.Fence) })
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

// boxStart starts the Box of a task the host holds and answers once it takes exec. A task the host does not have, or
// has a newer launch of, is refused: there is no Box to start.
func (r *Runner) boxStart(st Stream) error {
	var s wire.BoxStart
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
	if !found || wire.Newer(h.Fence, s.Fence) {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the host has no Box of this launch"}
	}
	started, err := r.cfg.Host.StartBox(r.ctx, h.Fence)
	if err != nil {
		return fmt.Errorf("runner: start the Box of %s: %w", s.Task, err)
	}
	return reply(st, wire.BoxStartReply{Started: started})
}

// release removes the task's containers whatever their fence.
func (r *Runner) release(st Stream) error {
	var s wire.TaskRelease
	if err := decode(st, &s); err != nil {
		return err
	}
	return r.down(st, s.Task, func(Held) bool { return true })
}

func (r *Runner) down(st Stream, task string, ok func(Held) bool) error {
	j := r.job(task)
	j.op.Lock()
	defer j.op.Unlock()
	h, found, err := r.held(r.ctx, task)
	if err != nil {
		return err
	}
	if found && ok(h) {
		r.unwatch(task)
		if err := r.cfg.Host.Down(r.ctx, h.Fence); err != nil {
			return fmt.Errorf("runner: down %s: %w", task, err)
		}
		for _, p := range h.Parts {
			r.hub.emit(wire.TaskWatchLine{Fence: h.Fence, Part: p.Name, State: Removed})
		}
	}
	return reply(st, struct{}{})
}

// Removed is the state of a part in a task.watch line once the runner took it down.
const Removed = "removed"

func (r *Runner) listOp(st Stream) error {
	if err := decode(st, &wire.TaskList{}); err != nil {
		return err
	}
	held, err := r.list(r.ctx)
	if err != nil {
		return err
	}
	out := wire.TaskListReply{Tasks: make([]wire.ListedTask, 0, len(held))}
	for _, h := range held {
		lt := wire.ListedTask{Fence: h.Fence}
		for _, p := range h.Parts {
			if p.Container != "" {
				lt.Containers = append(lt.Containers, p.Container)
			}
			lt.Parts = append(lt.Parts, wire.ListedPart{Name: p.Name, State: p.State, ExitCode: p.ExitCode})
		}
		out.Tasks = append(out.Tasks, lt)
	}
	return reply(st, out)
}

func (r *Runner) status(st Stream) error {
	if err := decode(st, &wire.RunnerStatus{}); err != nil {
		return err
	}
	held, err := r.list(r.ctx)
	if err != nil {
		return err
	}
	return reply(st, wire.RunnerStatusReply{Build: r.cfg.Build, Proto: wire.Proto, Slots: r.cfg.Slots, Tasks: len(held)})
}
