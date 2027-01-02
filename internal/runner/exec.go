package runner

import (
	"fmt"
	"strings"
	"syscall"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const (
	execPoll = time.Second
	// execFirstPoll is how soon a wait looks again at a command that runs; each look waits twice as long, up to execPoll.
	execFirstPoll = 50 * time.Millisecond
	maxExecWait   = 600 * time.Second
	// execGrace is how long a kill waits for an exec to end after each signal.
	execGrace = 5 * time.Second
)

// boxExec starts a command in a running Box of the launch and answers at once. The command runs on in the Box when
// the op, the link or the portal goes, and its files stay on the task's share.
func (r *Runner) boxExec(st Stream) error {
	var s wire.BoxExec
	if err := decode(st, &s); err != nil {
		return err
	}
	if strings.TrimSpace(s.Command) == "" {
		return &wire.Error{Code: wire.CodeBadRequest, Msg: "box.exec names no command"}
	}
	if s.Token != "" && !domain.IsExecToken(s.Token) {
		return &wire.Error{Code: wire.CodeBadRequest, Msg: "box.exec has a malformed token"}
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	n, err := r.cfg.Host.StartExec(r.ctx, s.Task, name, s.Dir, s.Command, s.Token)
	if err != nil {
		return fmt.Errorf("runner: exec in Box %s of %s: %w", name, s.Task, err)
	}
	return reply(st, startedOf(domain.Exec{Box: name, N: n}))
}

func startedOf(e domain.Exec) wire.BoxExecStarted {
	return wire.BoxExecStarted{N: e.N, Log: e.Log(), RC: e.RC()}
}

// runningBox is the Box the field names when the host runs it for the launch f, and a refusal that says why otherwise.
func (r *Runner) runningBox(f wire.Fence, field string) (domain.BoxName, error) {
	name, err := parseBox(field)
	if err != nil {
		return "", err
	}
	h, found, err := r.held(r.ctx, f.Task)
	if err != nil {
		return "", err
	}
	var why string
	switch {
	case !found || h.Fence != f:
		why = wire.NoLaunch
	case boxState(h, name) == Missing:
		why = fmt.Sprintf("this task has no Box %s", name)
	case boxState(h, name) == paused:
		why = wire.BoxAsleep(string(name))
	case boxState(h, name) != running:
		why = fmt.Sprintf("Box %s is stopped", name)
	default:
		return name, nil
	}
	return "", &wire.Error{Code: wire.CodeRefused, Msg: why}
}

// boxExecWait answers once the exec ended or is gone, or its wait ran out, with the head and tail of its output so far.
func (r *Runner) boxExecWait(st Stream) error {
	var s wire.BoxExecWait
	if err := decode(st, &s); err != nil {
		return err
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	e := domain.Exec{Box: name, N: s.N}
	look, err := r.awaitExec(s.Task, e, min(time.Duration(max(s.WaitSeconds, 0))*time.Second, maxExecWait))
	if err != nil {
		return err
	}
	r.lookedAt(s.Fence, e, look, toldRunning)
	got, err := r.execResult(s.Fence, e, look)
	if err != nil {
		return err
	}
	return reply(st, got)
}

// boxExecKill stops a running exec's whole process group, SIGTERM first and SIGKILL once execGrace passed, and answers
// as a wait does. The exec's own wrapper records its exit code, so a killed exec ends as the shell reports a signal:
// 128 plus its number. An exec that already ended or is gone is answered as it stands.
func (r *Runner) boxExecKill(st Stream) error {
	var s wire.BoxExecKill
	if err := decode(st, &s); err != nil {
		return err
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	e := domain.Exec{Box: name, N: s.N}
	look, err := r.killExec(s.Task, e)
	if err != nil {
		return err
	}
	r.lookedAt(s.Fence, e, look, toldStopping)
	got, err := r.execResult(s.Fence, e, look)
	if err != nil {
		return err
	}
	return reply(st, got)
}

// killExec signals a running exec until it ends or SIGKILL's grace passed, and gives how it stands then.
func (r *Runner) killExec(task string, e domain.Exec) (ExecLook, error) {
	look, err := r.awaitExec(task, e, 0)
	if err == nil && look.State == domain.ExecRunning {
		r.tellExec(task, e, seenKill, 0)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if err != nil || look.State != domain.ExecRunning {
			break
		}
		if err = r.cfg.Host.SignalExec(r.ctx, task, e.Box, e.N, sig); err != nil {
			return look, fmt.Errorf("runner: signal exec %d in Box %s of %s: %w", e.N, e.Box, task, err)
		}
		look, err = r.awaitExec(task, e, execGrace)
	}
	return look, err
}

func (r *Runner) awaitExec(task string, e domain.Exec, wait time.Duration) (ExecLook, error) {
	deadline := time.Now().Add(wait)
	for pause := execFirstPoll; ; pause = min(pause*2, execPoll) {
		look, err := r.cfg.Host.LookExec(r.ctx, task, e.Box, e.N)
		switch {
		case err != nil:
			return look, fmt.Errorf("runner: look at exec %d in Box %s of %s: %w", e.N, e.Box, task, err)
		case look.State == domain.ExecUnknown:
			return look, &wire.Error{Code: wire.CodeRefused, Msg: wire.NoExec(string(e.Box), e.N)}
		case look.State != domain.ExecRunning || !time.Now().Before(deadline):
			return look, nil
		}
		select {
		case <-time.After(pause):
		case <-r.ctx.Done():
			return look, fmt.Errorf("runner: wait for exec %d: %w", e.N, r.ctx.Err())
		}
	}
}

func (r *Runner) execResult(f wire.Fence, e domain.Exec, look ExecLook) (wire.BoxExecResult, error) {
	task := f.Task
	got := wire.BoxExecResult{BoxExecStarted: startedOf(e), Ended: look.State == domain.ExecEnded, Gone: look.State == domain.ExecGone, ExitCode: look.Code, Bytes: look.Bytes, Memory: look.Memory, RanSeconds: int64(look.Ran / time.Second)}
	if got.Ended && got.Memory > 0 {
		detail := fmt.Sprintf("Box %s command %d stopped for memory; commands in this Box may use %s", e.Box, e.N, domain.Size(got.Memory))
		r.send(r.job(task), f, domain.NoteText(domain.PhaseOutOfMemory, detail))
	}
	headLen, tailOff := execWindows(look.Bytes)
	var err error
	if got.Head, err = r.readExec(task, e, 0, headLen); err != nil || tailOff >= look.Bytes {
		return got, err
	}
	got.Tail, err = r.readExec(task, e, tailOff, look.Bytes-tailOff)
	return got, err
}

// execWindows are the bytes of a log of size the answer carries: the head's length, and where the tail starts, which
// is size when the head holds it all.
func execWindows(size int64) (headLen, tailOff int64) {
	if size <= wire.ExecHead+wire.ExecTail {
		return size, size
	}
	return wire.ExecHead, size - wire.ExecTail
}

func (r *Runner) readExec(task string, e domain.Exec, off, size int64) (string, error) {
	if size == 0 {
		return "", nil
	}
	out, err := r.cfg.Host.ReadExec(r.ctx, task, e.Box, e.N, off, size)
	if err != nil {
		return "", fmt.Errorf("runner: read the log of exec %d in Box %s: %w", e.N, e.Box, err)
	}
	return strings.ToValidUTF8(out, ""), nil
}
