package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"github.com/IniZio/moor/internal/domain"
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
	out, err := r.typeOrHold(q.Task, heldLine{ID: q.ID, Text: q.Text, By: q.By})
	if err != nil {
		return err
	}
	return reply(st, out)
}

// heldLine is a line held for the agent. ID names a line a person typed, which is noted by it once it went in; the
// prompt's line and a line sent with no id have none. By is who wrote it, a domain.Typist, empty when the sender did not say.
type heldLine struct {
	ID   string   `json:"id,omitempty"`
	Text string   `json:"text"`
	With []string `json:"with,omitempty"`
	By   string   `json:"by,omitempty"`
}

// ids are the ids of the people's lines l carries: its own, and those of the lines folded into it.
func (l heldLine) ids() []string {
	if l.ID == "" {
		return l.With
	}
	return append([]string{l.ID}, l.With...)
}

// UnmarshalJSON reads a held line as a runner before ids kept it, a bare string, too.
func (l *heldLine) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &l.Text) //nolint:wrapcheck // the caller wraps it
	}
	type plain heldLine
	return json.Unmarshal(b, (*plain)(l)) //nolint:wrapcheck // the caller wraps it
}

// knows tells whether the line of id is held or went in already, under typing, so a line sent twice goes in once.
func (j *job) knows(id string) bool {
	return id != "" && (j.out[id] || slices.ContainsFunc(j.held, func(l heldLine) bool { return slices.Contains(l.ids(), id) }))
}

// waits is what a line held now waits for, under typing: the agent to start, or to finish what is on its screen.
func (j *job) waits() string {
	if j.waiting() {
		return domain.HeldStart
	}
	return domain.HeldScreen
}

// typeOrHold types the line into the session, or holds it while the agent is not up, is blocked, or lines held before
// it wait, so the agent gets every line in order once it is ready. It says whether it held the line and why.
func (r *Runner) typeOrHold(task string, l heldLine) (wire.TermSendReply, error) {
	j := r.job(task)
	j.typing.Lock()
	defer j.typing.Unlock()
	switch {
	case l.ID != "" && j.out[l.ID]:
		return wire.TermSendReply{}, nil
	case j.knows(l.ID):
		return wire.TermSendReply{Held: true, Waits: j.waits()}, nil
	}
	if len(j.held) == 0 && !j.waiting() {
		err := r.cfg.Sessions.Type(r.ctx, task, l.Text)
		switch {
		case err == nil:
			j.markOut(l.ID)
			r.remember(j, l)
			return wire.TermSendReply{}, nil
		case !holds(err):
			return wire.TermSendReply{}, fmt.Errorf("runner: type into the session of %s: %w", task, err)
		}
	}
	waits := j.waits()
	j.held = append(j.held, l)
	r.saveHeld(j, task)
	return wire.TermSendReply{Held: true, Waits: waits}, nil
}

// holds tells whether a line the session refused waits for it to take lines, rather than failing.
func holds(err error) bool { return errors.Is(err, ErrBlocked) || errors.Is(err, ErrNotReady) }

// markOut records under typing that the line of id went in.
func (j *job) markOut(id string) {
	if id == "" {
		return
	}
	if j.out == nil {
		j.out = map[string]bool{}
	}
	j.out[id] = true
}

// keepHeld holds the lines people typed before the task started, after the prompt, each once.
func (r *Runner) keepHeld(j *job, s wire.TaskStart) {
	if len(s.Held) == 0 {
		return
	}
	r.loadHeld(j, s.Fence)
	j.typing.Lock()
	defer j.typing.Unlock()
	for _, l := range s.Held {
		if !j.knows(l.ID) {
			j.held = append(j.held, heldLine{ID: l.ID, Text: l.Text, By: string(domain.TypistPerson)})
		}
	}
	r.saveHeld(j, s.Task)
}

// typeHeld types the held lines in order, stopping at the first the session does not take, and notes each person's
// line that went in. A held prompt holds them all.
func (r *Runner) typeHeld(ctx context.Context, j *job, task string) {
	for _, id := range r.typeHeldLines(ctx, j, task) {
		r.mu.Lock()
		f := j.watching
		r.mu.Unlock()
		r.send(j, f, domain.NoteText(domain.PhaseLineOut, id))
	}
}

// typeHeldLines types the held lines it can and gives the ids of those that went in.
func (r *Runner) typeHeldLines(ctx context.Context, j *job, task string) []string {
	j.typing.Lock()
	defer j.typing.Unlock()
	var out []string
	for len(j.held) > 0 && !j.waiting() {
		l := j.held[0]
		if err := r.cfg.Sessions.Type(ctx, task, l.Text); err != nil {
			if !holds(err) {
				r.cfg.Log.Warn("type a held line", "task", task, "err", err)
			}
			break
		}
		j.held = j.held[1:]
		r.remember(j, l)
		for _, id := range l.ids() {
			j.markOut(id)
			out = append(out, id)
		}
		r.saveHeld(j, task)
	}
	return out
}

// dropHeld forgets the held lines of a session that ended, which nothing can type any more. The task's prompt stays.
func (r *Runner) dropHeld(j *job, task string) {
	j.typing.Lock()
	defer j.typing.Unlock()
	j.held = nil
	r.saveHeld(j, task)
}

// forgetHeld forgets all the runner keeps of a task it removes: its prompt, and the launches its session ran, so the
// task's next start is typed to as its first.
func (r *Runner) forgetHeld(j *job, task string) {
	j.typing.Lock()
	defer j.typing.Unlock()
	j.held, j.prompt, j.out = nil, nil, nil
	j.launch, j.listed, j.ended = "", "", false
	r.mu.Lock()
	j.typed = nil
	r.mu.Unlock()
	r.saveHeld(j, task)
}

// heldFile is the held lines of a task's launch as HeldDir keeps them with the ids of the lines that went in, and the
// task's typed prompt with the launch that got its line last.
type heldFile struct {
	Run    int64      `json:"run"`
	Lines  []heldLine `json:"lines"`
	Out    []string   `json:"out,omitempty"`
	Prompt *string    `json:"prompt,omitempty"`
	By     string     `json:"by,omitempty"`
	Done   string     `json:"done,omitempty"`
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
	if len(j.held) == 0 && j.prompt == nil && len(j.out) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.cfg.Log.Warn("remove the held lines", "task", task, "err", err)
		}
		return
	}
	r.mu.Lock()
	run := j.watching.Run
	r.mu.Unlock()
	h := heldFile{Run: run, Lines: j.held, Out: slices.Sorted(maps.Keys(j.out))}
	if j.prompt != nil {
		h.Prompt, h.By, h.Done = &j.prompt.text, j.prompt.by, j.prompt.done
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
	if len(j.held) > 0 || j.prompt != nil || len(j.out) > 0 {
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
		for _, id := range h.Out {
			j.markOut(id)
		}
	}
	if h.Prompt != nil {
		j.prompt = &typedPrompt{text: *h.Prompt, by: h.By, done: h.Done}
	}
}
