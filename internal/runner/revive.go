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

// revive starts the desk's parts the host holds again as they were, as a reboot or a Docker restart leaves them
// exited, then the agent's session in its desk, whose launcher resumes the agent's own. Every file is where it was, so a
// revive counts no resume and puts back and checks out nothing. A desk that ran on keeps its session, which the start
// joins. Every Box is left as it was found: the agent's next Box command starts a stopped one.
func (r *Runner) revive(ctx context.Context, j *job, s wire.TaskStart) (wire.TaskStartReply, error) {
	var out wire.TaskStartReply
	h, _, err := r.held(ctx, s.Task)
	if err != nil {
		return out, err
	}
	stopped := !slices.ContainsFunc(h.Parts, func(p Part) bool { return p.Name == deskPart && p.State == "running" })
	r.restarting(j, s.Fence, h.Parts)
	joined := !stopped && r.sessionRuns(j)
	if stopped {
		r.newDesk(j, s.Fence)
		defer r.setReviving(j, false)
	}
	box := Box{Fence: s.Fence, NoBox: true, EtcHosts: s.EtcHosts, Revive: true}
	if s.Images != nil {
		box.Images = *s.Images
	}
	if err := r.cfg.Host.Up(ctx, box); err != nil {
		return out, fmt.Errorf("runner: revive %s: %w", s.Task, err)
	}
	out.BoxImage, out.Harness = r.startedOn(ctx, s)
	harness, _, _ := strings.Cut(out.Harness, " ")
	r.knowHarness(j, harness)
	summary, err := r.handOver(ctx, j, &s, harness, stopped)
	if err != nil {
		return out, err
	}
	if err := r.cfg.Sessions.Start(ctx, s, harness); err != nil {
		return out, fmt.Errorf("runner: start the session of %s: %w", s.Task, err)
	}
	out.Summary, out.Joined = summary, joined
	if !joined {
		r.mu.Lock()
		j.revived, j.revivedOf = wire.Revived{At: time.Now(), Summary: summary}, s.Fence
		r.mu.Unlock()
	}
	r.watch(s.Fence)
	return out, r.emitParts(s.Task)
}

const deskPart = "desk"

// handOver gives a harness that keeps no session of its own the summary of the conversation its stopped desk lost, as a
// reopen without a saved session does, and drops the summary from s for any other revive. It says whether the agent
// gets the summary. A desk that started again still waits for its revived launch, as a runner that died after starting
// it finds, and a desk that ran on answers what this process told of the launch before, so a revive sent again converges.
func (r *Runner) handOver(ctx context.Context, j *job, s *wire.TaskStart, harness string, stopped bool) (bool, error) {
	if s.Handover == "" {
		return false, nil
	}
	if !stopped && !r.awaitsRevivedLaunch(j, s.Fence) {
		s.Handover = ""
		r.mu.Lock()
		defer r.mu.Unlock()
		return j.revivedOf == s.Fence && j.revived.Summary, nil
	}
	_, err := r.declaration(ctx, s.Task, harness)
	var none unresumed
	switch {
	case err == nil:
		s.Handover = ""
		return false, nil
	case !errors.As(err, &none):
		return false, fmt.Errorf("runner: read the session %s keeps: %w", harness, err)
	}
	if err := r.keepHandover(ctx, *s); err != nil {
		return false, err
	}
	if s.TypePrompt {
		j.typing.Lock()
		j.prompt = &typedPrompt{text: LaunchPrompt(*s)}
		r.saveHeld(j, s.Task)
		j.typing.Unlock()
	}
	return true, nil
}

func (r *Runner) awaitsRevivedLaunch(j *job, f wire.Fence) bool {
	r.loadHeld(j, f)
	j.typing.Lock()
	defer j.typing.Unlock()
	return j.prompt != nil && j.prompt.done == revivedLaunch
}

// revivedLaunch marks a typed prompt whose desk started again: the next launch of the harness resumes the agent's
// session, so it is given no line.
const revivedLaunch = "revived"

// newDesk forgets what the session of a stopped desk last told. Its herdr-core keeps the session's terminal, which
// shows finished once the desk starts again, so no finished session is told until the revive has started the session.
// A prompt no launch was typed is still owed, to the revived launch.
func (r *Runner) newDesk(j *job, f wire.Fence) {
	r.loadHeld(j, f)
	r.mu.Lock()
	j.session, j.reviving = nil, true
	r.mu.Unlock()
	j.typing.Lock()
	defer j.typing.Unlock()
	j.launch, j.listed = "", ""
	if j.prompt != nil && j.prompt.done != "" {
		j.prompt.done = revivedLaunch
		r.saveHeld(j, j.task)
	}
}

// restarting marks the down parts of f started now, before the revive starts them: one it fails to start is not again.
func (r *Runner) restarting(j *job, f wire.Fence, parts []Part) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.restartedOf != f {
		j.restarted, j.restartedOf = map[string]time.Time{}, f
	}
	for _, p := range parts {
		if _, box := domain.BoxOfPart(p.Name); !box && p.State != "running" {
			j.restarted[p.Name] = now
		}
	}
}

// sessionRuns says the session last told of j is live, as in a desk that ran on.
func (r *Runner) sessionRuns(j *job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return j.session != nil && j.session.State != wire.SessionFinished
}

func (r *Runner) partRevived(f wire.Fence, part string) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[f.Task]
	if j == nil || j.restartedOf != f {
		return time.Time{}
	}
	return j.restarted[part]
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

func (r *Runner) revivedOf(f wire.Fence) *wire.Revived {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.jobs[f.Task]
	if j == nil || j.revivedOf != f {
		return nil
	}
	rv := j.revived
	return &rv
}
