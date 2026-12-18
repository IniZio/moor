package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/IniZio/moor/internal/wire"
)

// outChunk is the most terminal output one out frame carries.
const outChunk = 8 << 10

var errNoDesk = &wire.Error{Code: wire.CodeRefused, Msg: "the host has no desk for this task"}

// hasDesk refuses an op on a task the host holds none of.
func (r *Runner) hasDesk(task string) error {
	_, ok, err := r.held(r.ctx, task)
	switch {
	case err != nil:
		return err
	case !ok:
		return errNoDesk
	}
	return nil
}

// termAttach puts one viewer on the task's session and carries its frames until either end goes. Its
// own hc attach ends with it, the session does not. An observer's keys and size are dropped here too.
func (r *Runner) termAttach(st Stream) error {
	var a wire.TermAttach
	if err := decode(st, &a); err != nil {
		return err
	}
	if (a.Mode != wire.TermWrite && a.Mode != wire.TermObserve) || a.Cols == 0 || a.Rows == 0 {
		return errors.Join(errBadRequest, fmt.Errorf("mode %q at %dx%d", a.Mode, a.Cols, a.Rows))
	}
	if err := r.hasDesk(a.Task); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	tty, err := r.cfg.Sessions.Attach(ctx, a)
	if err != nil {
		return fmt.Errorf("runner: attach to the session of %s: %w", a.Task, err)
	}
	return carry(st, tty, a.Mode == wire.TermWrite)
}

// boxShell opens a shell in the launch's running Box the op names and carries its frames until either end goes, which
// ends the shell.
func (r *Runner) boxShell(st Stream) error {
	var s wire.BoxShell
	if err := decode(st, &s); err != nil {
		return err
	}
	if s.Cols == 0 || s.Rows == 0 {
		return errors.Join(errBadRequest, fmt.Errorf("a shell at %dx%d", s.Cols, s.Rows))
	}
	name, err := r.runningBox(s.Fence, s.Name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	tty, err := r.cfg.Host.Shell(ctx, s.Task, name, wire.Size{Cols: s.Cols, Rows: s.Rows})
	if err != nil {
		return fmt.Errorf("runner: shell in Box %s of %s: %w", name, s.Task, err)
	}
	return carry(st, tty, true)
}

// carry answers the op, then passes the stream's frames to tty and its output back until either end goes. It closes tty.
func carry(st Stream, tty TTY, write bool) error {
	defer func() { _ = tty.Close() }()
	if err := reply(st, struct{}{}); err != nil {
		return err
	}
	go func() {
		keys(st, tty, write)
		_ = tty.Close()
	}()
	screenOut(st, tty)
	return nil
}

// screenOut sends the viewer's terminal output until it ends, then an exit frame.
func screenOut(st Stream, tty TTY) {
	buf := make([]byte, outChunk)
	for {
		n, err := tty.Read(buf)
		if n > 0 && wire.WriteTerm(st, wire.TermOut, buf[:n]) != nil {
			return
		}
		if err != nil {
			_ = wire.WriteTerm(st, wire.TermExit, nil)
			return
		}
	}
}

// keys feeds in and resize frames to the viewer's terminal until the stream ends.
func keys(st Stream, tty TTY, write bool) {
	for {
		kind, b, err := wire.ReadTerm(st)
		if err != nil || (write && apply(tty, kind, b) != nil) {
			return
		}
	}
}

// apply passes one frame to the terminal. A bad size is dropped, a dead terminal ends the viewer.
func apply(tty TTY, kind wire.TermFrame, b []byte) error {
	switch kind {
	case wire.TermIn:
		_, err := tty.Write(b)
		return err //nolint:wrapcheck // the caller only stops on it
	case wire.TermResize:
		if s, err := wire.SizeOf(b); err == nil {
			_ = tty.Resize(s)
		}
	case wire.TermOut, wire.TermExit:
	}
	return nil
}

func (r *Runner) termRead(st Stream) error {
	var q wire.TermRead
	if err := decode(st, &q); err != nil {
		return err
	}
	if err := r.hasDesk(q.Task); err != nil {
		return err
	}
	text, err := r.cfg.Sessions.Screen(r.ctx, q.Task, q.Lines)
	if err != nil {
		return fmt.Errorf("runner: read the screen of %s: %w", q.Task, err)
	}
	return reply(st, wire.TermReadReply{Text: text})
}

func (r *Runner) termSend(st Stream) error {
	var q wire.TermSend
	if err := decode(st, &q); err != nil {
		return err
	}
	if err := r.hasDesk(q.Task); err != nil {
		return err
	}
	held, err := r.typeOrHold(q.Task, q.Text)
	if err != nil {
		return err
	}
	return reply(st, wire.TermSendReply{Held: held})
}

// typeOrHold types text into the session, or holds it while the agent is blocked or lines held before it wait, so the
// agent gets every line in order once it is ready. It says whether it held the line.
func (r *Runner) typeOrHold(task, text string) (bool, error) {
	j := r.job(task)
	j.typing.Lock()
	defer j.typing.Unlock()
	if len(j.held) == 0 && !j.waiting() {
		err := r.cfg.Sessions.Type(r.ctx, task, text)
		switch {
		case err == nil:
			return false, nil
		case !errors.Is(err, ErrBlocked):
			return false, fmt.Errorf("runner: type into the session of %s: %w", task, err)
		}
	}
	j.held = append(j.held, text)
	r.saveHeld(j, task)
	return true, nil
}

// typeHeld types the held lines in order, stopping at the first the session does not take. A held prompt holds them all.
func (r *Runner) typeHeld(ctx context.Context, j *job, task string) {
	j.typing.Lock()
	defer j.typing.Unlock()
	for len(j.held) > 0 && !j.waiting() {
		if err := r.cfg.Sessions.Type(ctx, task, j.held[0]); err != nil {
			if !errors.Is(err, ErrBlocked) {
				r.cfg.Log.Warn("type a held line", "task", task, "err", err)
			}
			return
		}
		j.held = j.held[1:]
		r.saveHeld(j, task)
	}
}

// dropHeld forgets the held lines of a session that ended, which nothing can type any more. The task's prompt stays.
func (r *Runner) dropHeld(j *job, task string) {
	j.typing.Lock()
	defer j.typing.Unlock()
	j.held = nil
	r.saveHeld(j, task)
}

// forgetHeld forgets all the runner keeps of a task it removes, its prompt too.
func (r *Runner) forgetHeld(j *job, task string) {
	j.typing.Lock()
	defer j.typing.Unlock()
	j.held, j.prompt = nil, nil
	r.saveHeld(j, task)
}

// heldFile is the held lines of a task's launch as HeldDir keeps them, and the task's typed prompt with the launch that
// got its line last.
type heldFile struct {
	Run    int64    `json:"run"`
	Lines  []string `json:"lines"`
	Prompt *string  `json:"prompt,omitempty"`
	Done   string   `json:"done,omitempty"`
}

func (r *Runner) heldPath(task string) string {
	if r.cfg.HeldDir == "" {
		return ""
	}
	return filepath.Join(r.cfg.HeldDir, url.PathEscape(task)+".json")
}

// saveHeld writes the task's held lines and prompt under j.typing, or removes the file once neither is left.
func (r *Runner) saveHeld(j *job, task string) {
	path := r.heldPath(task)
	if path == "" {
		return
	}
	if len(j.held) == 0 && j.prompt == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.cfg.Log.Warn("remove the held lines", "task", task, "err", err)
		}
		return
	}
	r.mu.Lock()
	run := j.watching.Run
	r.mu.Unlock()
	h := heldFile{Run: run, Lines: j.held}
	if j.prompt != nil {
		h.Prompt, h.Done = &j.prompt.text, j.prompt.done
	}
	if err := writeHeld(path, h); err != nil {
		r.cfg.Log.Warn("keep the held lines", "task", task, "err", err)
	}
}

func writeHeld(path string, h heldFile) error {
	b, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("make the directory: %w", err)
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// loadHeld takes back what a runner before this one kept of the task: its prompt, and the lines held for the launch f.
// Lines of another launch are dropped, since its session is gone.
func (r *Runner) loadHeld(j *job, f wire.Fence) {
	path := r.heldPath(f.Task)
	if path == "" {
		return
	}
	j.typing.Lock()
	defer j.typing.Unlock()
	if len(j.held) > 0 || j.prompt != nil {
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var h heldFile
	if err == nil {
		err = json.Unmarshal(b, &h)
	}
	if err != nil {
		_ = os.Remove(path)
		return
	}
	if h.Run == f.Run {
		j.held = h.Lines
	}
	if h.Prompt != nil {
		j.prompt = &typedPrompt{text: *h.Prompt, done: h.Done}
	}
}
