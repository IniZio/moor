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
	wire.KindTaskStart:      (*Runner).start,
	wire.KindTaskStop:       (*Runner).stopTask,
	wire.KindBoxStop:        (*Runner).boxStop,
	wire.KindBoxSleep:       (*Runner).boxSleep,
	wire.KindBoxStart:       (*Runner).boxStart,
	wire.KindBoxExec:        (*Runner).boxExec,
	wire.KindBoxExecWait:    (*Runner).boxExecWait,
	wire.KindBoxExecKill:    (*Runner).boxExecKill,
	wire.KindTaskRelease:    (*Runner).release,
	wire.KindTaskList:       (*Runner).listOp,
	wire.KindTaskWatch:      (*Runner).watchOp,
	wire.KindRunnerStatus:   (*Runner).status,
	wire.KindRunnerReport:   (*Runner).report,
	wire.KindTermAttach:     (*Runner).termAttach,
	wire.KindBoxShell:       (*Runner).boxShell,
	wire.KindBoxScreen:      (*Runner).boxScreen,
	wire.KindBoxSSH:         (*Runner).boxSSH,
	wire.KindBoxMake:        (*Runner).boxMake,
	wire.KindTermRead:       (*Runner).termRead,
	wire.KindTermSend:       (*Runner).termSend,
	wire.KindTermTools:      (*Runner).termTools,
	wire.KindUpdate:         (*Runner).update,
	wire.KindImages:         (*Runner).prefetch,
	wire.KindWarmBuild:      (*Runner).warmBuild,
	wire.KindWarmSave:       (*Runner).warmSave,
	wire.KindWarmCheck:      (*Runner).warmCheck,
	wire.KindWarmRemove:     (*Runner).warmRemove,
	wire.KindGitCacheList:   (*Runner).gitCacheList,
	wire.KindGitCacheRemove: (*Runner).gitCacheRemove,
	wire.KindResultScan:     (*Runner).resultScan,
	wire.KindResultUpload:   (*Runner).resultUpload,
	wire.KindForgeClone:     (*Runner).forgeClone,
	wire.KindSessionScan:    (*Runner).sessionScan,
	wire.KindSessionUpload:  (*Runner).sessionUpload,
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
	err := h(r, st)
	switch {
	case err == nil:
		return
	case errors.Is(context.Cause(r.ctx), ErrUpdated):
		r.cfg.Log.Info("cut by the restart for an update; the portal asks again on the next link", "op", st.Op(), "err", err)
	default:
		r.cfg.Log.Warn("op failed", "op", st.Op(), "err", err)
	}
	_ = st.Fail(asWire(err))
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
	var offer wire.ImagesOffer
	if err := decode(st, &offer); err != nil {
		return err
	}
	im := offer.Images
	pulled := r.cfg.Host.Pull(r.ctx, im)
	if pulled != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("pull the portal's images", "err", pulled)
	}
	box, err := r.cfg.Host.BoxContent(r.ctx, im)
	if err != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("read the Box image's content", "err", err)
	}
	if pulled == nil {
		r.wg.Go(func() { r.removeOld(im, offer.Keep) })
	}
	return reply(st, wire.ImagesReply{Box: box})
}

func (r *Runner) removeOld(im wire.Images, keep []string) {
	removed, err := r.cfg.Host.RemoveOldImages(r.ctx, im, keep)
	for _, x := range removed {
		r.cfg.Log.Info("removed an old task image", "image", x.Image, "image_bytes", x.Bytes)
	}
	if err != nil && r.ctx.Err() == nil {
		r.cfg.Log.Warn("remove old task images", "err", err)
	}
}

// start brings the desk up, the repository checked out and the session live. With LazyBox there is no Box until a
// box.start with a spec; a portal before ProtoLazyBox sends none and gets the Box set up first. An equal fence joins, a
// newer one replaces what differs, an older one is refused, and a failed start answers its failure again.
func (r *Runner) start(st Stream) error {
	var s wire.TaskStart
	if err := decode(st, &s); err != nil {
		return err
	}
	if err := r.boot(); err != nil {
		return err
	}
	j := r.job(s.Task)
	ctx, end := r.cancellable(j)
	defer end()
	j.op.Lock()
	defer j.op.Unlock()
	if err := cutShort(ctx); err != nil {
		return err
	}
	resumed, err := r.admit(ctx, j, s.Fence)
	if err != nil {
		return reviveWaits(s, err)
	}
	if j.failed == s.Fence {
		return j.failure
	}
	r.land(j, s.Fence)
	var started wire.TaskStartReply
	if s.Revive {
		started, err = r.revive(ctx, j, s)
	} else {
		started, err = r.bringUp(ctx, j, s, resumed)
	}
	if err != nil {
		return r.startFailed(j, s, err)
	}
	return reply(st, started)
}

// startFailed keeps the failure of s, which a start sent again answers, unless it was cut short or waits on Docker.
func (r *Runner) startFailed(j *job, s wire.TaskStart, err error) error {
	if err := reviveWaits(s, err); errors.Is(err, &wire.Error{Code: wire.CodeBusy}) {
		return err
	}
	if !errors.Is(err, context.Canceled) {
		j.failed, j.failure = s.Fence, err
	}
	return err
}

// reviveWaits answers busy a revive Docker did not answer, as one stopping with the host, so the portal sends it again.
func reviveWaits(s wire.TaskStart, err error) error {
	if s.Revive && errors.Is(err, domain.ErrDockerDown) {
		return &wire.Error{Code: wire.CodeBusy, Msg: err.Error()}
	}
	return err
}

func (r *Runner) bringUp(ctx context.Context, j *job, s wire.TaskStart, resumed bool) (wire.TaskStartReply, error) {
	var out wire.TaskStartReply
	if err := r.readyHeldBox(ctx, s); err != nil {
		return out, err
	}
	if err := r.up(ctx, j, s, resumed); err != nil {
		return out, err
	}
	r.send(j, s.Fence, domain.NoteText(domain.PhaseDesk, r.cfg.Machine))
	r.restore(ctx, j, &s)
	var err error
	var later []beside
	switch {
	case s.In != nil:
		out, err = r.checkOutIn(ctx, j, s)
		if se := (*setupError)(nil); errors.As(err, &se) {
			err = nil
		}
	case s.Prefetch:
		var commits []wire.RepoCommit
		commits, later = r.placeRepos(ctx, j, s)
		out.Prefetched = &wire.Prefetched{Commits: commits}
	case s.LazyBox:
		out.Commit, err = r.readerCheckout(ctx, j, s)
	default:
		var got wire.BoxStartReply
		got, err = r.fillBox(ctx, j, s.Fence, domain.MainBox, boxSpecOf(s), false)
		out.Commit = got.Commit
	}
	if err != nil {
		return out, err
	}
	if err := r.keepStart(ctx, j, s); err != nil {
		return out, err
	}
	out.BoxImage, out.Harness = r.startedOn(ctx, s)
	harness, _, _ := strings.Cut(out.Harness, " ")
	r.knowHarness(j, harness)
	if err := r.cfg.Sessions.Start(ctx, s, harness); err != nil {
		return out, fmt.Errorf("runner: start the session of %s: %w", s.Task, err)
	}
	r.fly(j, s.Fence, later)
	r.watch(s.Fence)
	if !s.TypePrompt {
		r.send(j, s.Fence, domain.PhasePrompt)
	}
	return out, r.emitParts(s.Task)
}

// startedOn is the Box image's id and the harness with its version, empty when the host cannot read them.
func (r *Runner) startedOn(ctx context.Context, s wire.TaskStart) (boxImage, harness string) {
	var im wire.Images
	if s.Images != nil {
		im = *s.Images
	}
	got, err := r.cfg.Host.StartedOn(ctx, im, s.Harness)
	if err != nil {
		r.cfg.Log.Warn("read what the task started on", "task", s.Task, "err", err)
	}
	return got.BoxImage, got.Harness
}

// admit refuses a launch older than the one the host runs, and says whether a runner before this one began this launch.
func (r *Runner) admit(ctx context.Context, j *job, f wire.Fence) (resumed bool, err error) {
	h, ok, err := r.held(ctx, f.Task)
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

// up brings up the task's parts, the Box only for a start that wants it at once.
func (r *Runner) up(ctx context.Context, j *job, s wire.TaskStart, resumed bool) error {
	lazy := s.LazyBox || s.Prefetch || s.In != nil
	box := Box{Fence: s.Fence, Proxies: s.Proxies, Note: r.upNote(j, s.Fence), NoBox: lazy}
	if s.In != nil {
		box.In = s.In.Task
	}
	if !lazy {
		box.Env, box.Warm, box.EtcHosts = s.BoxEnv, s.Warm, s.EtcHosts
	}
	if s.Images != nil {
		box.Images = *s.Images
	}
	if err := r.cfg.Host.Up(ctx, box); err != nil {
		return fmt.Errorf("runner: up %s: %w", s.Task, err)
	}
	if !resumed {
		return nil
	}
	return r.resume(ctx, j, s.Fence)
}

// readerCheckout checks the repository out before the task has a Box, through its mirror filled first, and notes both.
// The mirror never fails the start; a broken one is removed, so the next start fills afresh. It gives the commit checked out.
func (r *Runner) readerCheckout(ctx context.Context, j *job, s wire.TaskStart) (string, error) {
	c := r.checkoutOf(s.Task, s.Repo, s.Ref, s.Commit, s.Git)
	c.Reader = &Reader{Fence: s.Fence}
	if s.Images != nil {
		c.Reader.Images = *s.Images
	}
	repo := domain.Repo{Host: domain.RepoHost(s.Repo.Host), Path: domain.RepoPath(s.Repo.Path)}
	use, filled := r.fillGitCache(ctx, j, s, GitCacheFill{Fence: s.Fence, Images: c.Reader.Images, Repo: repo, URL: c.URL, GitCache: r.cfg.GitCache})
	lim := use.CheckoutLimits(s.Ref, s.Commit, r.cfg.GitCache.Limits)
	if use.Used() {
		c.Reader.Mirror, c.Reader.MirrorBound = repo, lim.CheckoutBound
	}
	checkedOut, err := r.cfg.Host.Checkout(ctx, c)
	if err != nil {
		if filled {
			r.send(j, s.Fence, use.Note())
		}
		return "", fmt.Errorf("check out %s/%s: %w", s.Repo.Host, s.Repo.Path, err)
	}
	r.send(j, s.Fence, domain.NoteText(domain.PhaseCheckout, checkedOut.What))
	if !filled {
		return checkedOut.Head, nil
	}
	use = use.Checked(checkedOut.Mirror, lim)
	r.send(j, s.Fence, use.Note())
	if use.State() == domain.GitCacheBroken {
		r.removeMirror(ctx, repo)
	}
	return checkedOut.Head, nil
}

// fillGitCache fills once per launch: a repeated start finds the work tree checked out, so it needs no mirror.
func (r *Runner) fillGitCache(ctx context.Context, j *job, s wire.TaskStart, f GitCacheFill) (domain.GitCacheUse, bool) {
	if r.noted(j, s.Fence, domain.PhaseGitCache) {
		return domain.GitCacheUse{}, false
	}
	use, err := r.cfg.Host.FillGitCache(ctx, f)
	if err != nil {
		use = domain.NewGitCacheNotUsed(err.Error())
	}
	return use, true
}

func (r *Runner) removeMirror(ctx context.Context, repo domain.Repo) {
	got, err := r.cfg.Host.RemoveGitCache(ctx, []domain.Repo{repo})
	switch {
	case err != nil:
		r.cfg.Log.Warn("remove a broken git mirror", "repo", domain.MirrorKey(repo), "err", err)
	case len(got.Busy) > 0:
		r.cfg.Log.Info("kept a broken git mirror another task still reads", "repo", domain.MirrorKey(repo))
	}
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
func (r *Runner) resume(ctx context.Context, j *job, f wire.Fence) error {
	n, err := r.cfg.Host.Resumed(ctx, f)
	if err != nil {
		return fmt.Errorf("runner: count the resumed starts of %s: %w", f.Task, err)
	}
	if n > maxResumes {
		return &wire.Error{Code: wire.CodeRefused, Msg: "the runner restarted twice while the task was starting, so its start is not carried on again"}
	}
	r.send(j, f, domain.NoteText(domain.PhaseResumed, "the runner restarted while the task was starting; it carried on from what the task held"))
	return nil
}

// checkoutOf is what the task checks out: the event's ref and commit, or with none the default branch.
func (r *Runner) checkoutOf(task string, repo wire.Repo, ref, commit string, git *wire.GitIdentity) Checkout {
	c := Checkout{Task: task, URL: r.cloneURL(repo), Host: repo.Host, Ref: ref, Commit: commit}
	if git != nil {
		c.Git = *git
	}
	return c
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
	if err := r.boot(); err != nil {
		return err
	}
	ctx := r.ctx
	if b.BudgetSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(b.BudgetSeconds)*time.Second)
		defer cancel()
	}
	built, err := r.cfg.Host.BuildWarm(ctx, WarmBuild{WarmBuild: b, URL: r.cloneURL(b.Repo), GitCache: r.cfg.GitCache})
	if built.GitCache.State() == domain.GitCacheBroken {
		r.removeMirror(r.ctx, domain.Repo{Host: domain.RepoHost(b.Repo.Host), Path: domain.RepoPath(b.Repo.Path)})
	}
	if err != nil {
		return fmt.Errorf("build the warm state of %s/%s: %w", b.Repo.Host, b.Repo.Path, err)
	}
	return reply(st, wire.WarmBuildReply{State: built.State})
}

// warmRemove removes the warm states the portal names, and what a build that died left, and, when the portal names the
// keys it knows, the old states of every other key. It logs each removal with the size of its image and its volume. A Box that still runs from a state keeps it, and the answer names it. A failure is
// logged and answered with what went, the failed keys named.
func (r *Runner) warmRemove(st Stream) error {
	var b wire.WarmRemove
	if err := decode(st, &b); err != nil {
		return err
	}
	got, err := r.cfg.Host.RemoveWarm(r.ctx, b.Keys)
	if b.Known != nil {
		gone, uerr := r.cfg.Host.RemoveUnrecorded(r.ctx, *b.Known)
		got.Gone, err = append(got.Gone, gone...), errors.Join(err, uerr)
	}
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
		r.cfg.Log.Warn("warm states left for the next pass", "failed", got.Failed, "err", err)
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

// release removes the task's containers whatever their fence.
func (r *Runner) release(st Stream) error {
	var s wire.TaskRelease
	if err := decode(st, &s); err != nil {
		return err
	}
	return r.down(st, s.Task, func(Held) bool { return true })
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
			lt.Parts = append(lt.Parts, wire.ListedPart{Name: p.Name, State: p.State, ExitCode: p.ExitCode, FinishedAt: p.FinishedAt, RevivedAt: r.partRevived(h.Fence, p.Name)})
		}
		lt.Revived = r.revivedOf(h.Fence)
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
