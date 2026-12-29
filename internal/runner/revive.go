package runner

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/wire"
)

// revive starts the parts of the launch the host holds again as they were, as a reboot or a Docker restart leaves them
// exited, then the agent's session in its desk, whose launcher resumes the agent's own. Every file is where it was, so a
// revive counts no resume and puts back, checks out and types nothing. A desk that ran on keeps its session, which the
// start joins.
func (r *Runner) revive(ctx context.Context, j *job, s wire.TaskStart) (wire.TaskStartReply, error) {
	var out wire.TaskStartReply
	h, _, err := r.held(ctx, s.Task)
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(h.Parts, func(p Part) bool { return p.Name == deskPart && p.State == "running" }) {
		r.newDesk(j, s.Fence)
		defer r.setReviving(j, false)
	}
	box := Box{Fence: s.Fence, NoBox: s.LazyBox || s.Prefetch, EtcHosts: s.EtcHosts, Revive: true}
	if s.Images != nil {
		box.Images = *s.Images
	}
	if err := r.cfg.Host.Up(ctx, box); err != nil {
		return out, fmt.Errorf("runner: revive %s: %w", s.Task, err)
	}
	out.BoxImage, out.Harness = r.startedOn(ctx, s)
	harness, _, _ := strings.Cut(out.Harness, " ")
	r.knowHarness(j, harness)
	if err := r.cfg.Sessions.Start(ctx, s, harness); err != nil {
		return out, fmt.Errorf("runner: start the session of %s: %w", s.Task, err)
	}
	r.watch(s.Fence)
	return out, r.emitParts(s.Task)
}

const deskPart = "desk"

// revivedLaunch marks a typed prompt whose desk started again: the next launch of the harness resumes the agent's
// session, so it is given no line.
const revivedLaunch = "revived"

// newDesk forgets what the session of a stopped desk last told. Its herdr-core keeps the session's terminal, which
// shows finished once the desk starts again, so no finished session is told until the revive has started the session.
func (r *Runner) newDesk(j *job, f wire.Fence) {
	r.loadHeld(j, f)
	r.mu.Lock()
	j.session, j.reviving = nil, true
	r.mu.Unlock()
	j.typing.Lock()
	defer j.typing.Unlock()
	j.launch, j.listed = "", ""
	if j.prompt != nil {
		j.prompt.done = revivedLaunch
		r.saveHeld(j, j.task)
	}
}

func (r *Runner) setReviving(j *job, on bool) {
	r.mu.Lock()
	j.reviving = on
	r.mu.Unlock()
}

func (r *Runner) isReviving(j *job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return j.reviving
}
