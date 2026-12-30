package machine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// HolderFresh is how recently another replica must have heard the runner to be dialled for a terminal.
const HolderFresh = 60 * time.Second

// TermHolder says where the task's terminal is served: here, or at the holder another replica named
// when it took the machine's link. A task with no desk, or whose machine is gone, has no live session. One whose
// machine no replica heard lately has its link moving, as during a deploy.
func (c *Control) TermHolder(ctx context.Context, id domain.TaskID) (string, bool, error) {
	host, err := c.termHost(ctx, id)
	if err != nil {
		return "", false, err
	}
	if _, ok := c.held(host); ok {
		return "", true, nil
	}
	m, err := c.cfg.Store.Machine(ctx, host)
	if errors.Is(err, domain.ErrNotFound) {
		return "", false, fmt.Errorf("terminal of %s: its host is gone: %w", id, domain.ErrNoSession)
	}
	if err != nil {
		return "", false, fmt.Errorf("terminal of %s: %w", id, err)
	}
	switch {
	case m.Holder == "" || c.cfg.Clock.Now().Sub(m.HeardAt) > HolderFresh:
		return "", false, fmt.Errorf("terminal of %s: its host is not linked: %w", id, domain.ErrLinkMoving)
	case m.Holder == c.cfg.Holder:
		return "", false, fmt.Errorf("terminal of %s: its link is starting or ending on this replica: %w", id, domain.ErrLinkMoving)
	}
	return m.Holder, false, nil
}

// termHost is the host of id's launch, or of a held Box asleep, which a wake on that host's link starts again.
func (c *Control) termHost(ctx context.Context, id domain.TaskID) (domain.RunnerID, error) {
	host, _, err := c.launchOf(ctx, id)
	if !errors.Is(err, domain.ErrNoSession) || !domain.IsHeldBox(id) {
		return host, err
	}
	if b, berr := c.heldRow(ctx, id); berr == nil && b.State == domain.HeldBoxAsleep {
		return b.Host, nil
	}
	return host, err
}

// launchOf is the host and launch that run the Boxes of id: a task's desk, or a held Box's one launch while it runs.
func (c *Control) launchOf(ctx context.Context, id domain.TaskID) (domain.RunnerID, wire.Fence, error) {
	if !domain.IsHeldBox(id) || c.cfg.Boxes == nil {
		t, err := c.deskOf(ctx, id)
		return t.Runner, fenceOf(t), err
	}
	b, err := c.cfg.Boxes.BoxByKey(ctx, id)
	if err != nil {
		return "", wire.Fence{}, fmt.Errorf("held Box %s: %w", id, err)
	}
	if b.State != domain.HeldBoxRunning {
		return "", wire.Fence{}, fmt.Errorf("held Box %s is %s: %w", id, b.State, domain.ErrNoSession)
	}
	return b.Host, heldFence(b.Key), nil
}

func (c *Control) deskOf(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	t, err := c.cfg.Store.Load(ctx, id)
	if err != nil {
		return domain.Task{}, fmt.Errorf("terminal of %s: %w", id, err)
	}
	if t.Runner == "" || t.State == domain.Queued {
		return domain.Task{}, fmt.Errorf("terminal of %s: %w", id, domain.ErrNoSession)
	}
	v, err := c.verdict(ctx, t, true)
	if err != nil {
		return domain.Task{}, fmt.Errorf("terminal of %s: %w", id, err)
	}
	if v != keep {
		return domain.Task{}, fmt.Errorf("terminal of %s: %w", id, domain.ErrNoSession)
	}
	return t, nil
}

// open opens op on the link of the task's machine, which this replica must hold. A runner that says it
// has no desk for the task means there is no session.
func (c *Control) open(ctx context.Context, id domain.TaskID, op wire.Kind, body, out any) (Stream, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return nil, err
	}
	return c.openOn(ctx, t, op, body, out)
}

func (c *Control) openOn(ctx context.Context, t domain.Task, op wire.Kind, body, out any) (Stream, error) {
	return c.openAt(ctx, t.Runner, t.ID, op, body, out)
}

// openAt opens op for id on the link of host, which this replica must hold.
func (c *Control) openAt(ctx context.Context, host domain.RunnerID, id domain.TaskID, op wire.Kind, body, out any) (Stream, error) {
	h, ok := c.held(host)
	if !ok {
		return nil, fmt.Errorf("terminal of %s: the link moved off this replica: %w", id, domain.ErrLinkMoving)
	}
	st, err := h.link.Open(ctx, op, body, out)
	if errors.Is(err, &wire.Error{Code: wire.CodeRefused}) {
		return nil, fmt.Errorf("%s of %s: %w: %w", op, id, domain.ErrNoSession, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s of %s: %w", op, id, err)
	}
	return st, nil
}

// TermAttach opens a viewer's byte stream on the task's session. Closing the stream ends the viewer.
func (c *Control) TermAttach(ctx context.Context, id domain.TaskID, a wire.TermAttach) (Stream, error) {
	a.Task = string(id)
	return c.open(ctx, id, wire.KindTermAttach, a, nil)
}

// BoxShell opens a fresh shell in the task's running Box name, carried as term.attach frames. Closing the stream ends
// the shell. A runner before ProtoBoxShellName opens one in main only, so it is asked for no other.
func (c *Control) BoxShell(ctx context.Context, id domain.TaskID, name domain.BoxName, s wire.Size) (Stream, error) {
	host, f, err := c.boxesOf(ctx, id)
	if err != nil {
		return nil, err
	}
	need := wire.ProtoBoxShell
	if name != domain.MainBox {
		need = wire.ProtoBoxShellName
	}
	if h, ok := c.held(host); ok && h.proto < need {
		return nil, fmt.Errorf("box shell of %s in Box %s: its runner speaks protocol %d, before %d, which opens it: %w: %w", id, name, h.proto, need, domain.ErrOldRunner, domain.ErrRefused)
	}
	return c.openAt(ctx, host, id, wire.KindBoxShell, wire.BoxShell{Fence: f, Name: name.Field(), Cols: s.Cols, Rows: s.Rows}, nil)
}

// Screen reads the session's screen as text, with lines of scrollback above it.
func (c *Control) Screen(ctx context.Context, id domain.TaskID, lines int) (string, error) {
	var out wire.TermReadReply
	st, err := c.open(ctx, id, wire.KindTermRead, wire.TermRead{Task: string(id), Lines: lines}, &out)
	if err != nil {
		return "", err
	}
	_ = st.Close()
	return out.Text, nil
}

// Type types text into the session and presses enter. It says what the line waits for when the runner held it
// instead, domain.HeldStart or domain.HeldScreen, to type it once the agent is ready: empty when it went in. line names
// a person's line, which the runner notes by it once it went in; a runner before ProtoHeldLines gets no name.
func (c *Control) Type(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	_, _, waits, err := c.typeLine(ctx, id, text, line)
	return waits, err
}

// TypeHeld types a person's held line as Type does, and notes it out when it went in at once or went to a runner that
// cannot name it: the runner notes only the named lines it held. A line that waitsWake stays held for the sweep.
func (c *Control) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	if c.waitsWake(ctx, id) {
		return domain.HeldScreen, nil
	}
	t, named, waits, err := c.typeLine(ctx, id, text, line)
	if err != nil || (named && waits != "") {
		return waits, err
	}
	out := task.Report{Kind: task.Noted, Run: t.Run, Runner: t.Runner, Text: domain.NoteText(domain.PhaseLineOut, line)}
	if _, err := c.cfg.Tasks.Report(ctx, id, out); err != nil && !errors.Is(err, task.ErrStaleReport) && !errors.Is(err, domain.ErrRefused) {
		return waits, fmt.Errorf("note the held line out of %s: %w", id, err)
	}
	return waits, nil
}

// waitsWake tells a task whose Box sleeps, so the sweep wakes it before its lines; a failed read types them as before.
func (c *Control) waitsWake(ctx context.Context, id domain.TaskID) bool {
	rows, err := c.rowsOf(ctx, id)
	return err == nil && slices.ContainsFunc(domain.BoxStatesOf(rows), func(b domain.NamedBox) bool { return b.State == domain.BoxAsleep })
}

// typeLine sends the line to the task's runner. named says the runner got the line's name, so it notes the line by it.
func (c *Control) typeLine(ctx context.Context, id domain.TaskID, text, line string) (domain.Task, bool, string, error) {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return t, false, "", err
	}
	if h, ok := c.held(t.Runner); ok && h.proto < wire.ProtoHeldLines {
		line = ""
	}
	var out wire.TermSendReply
	st, err := c.openOn(ctx, t, wire.KindTermSend, wire.TermSend{Task: string(id), Text: text, ID: line}, &out)
	if err != nil {
		return t, false, "", err
	}
	_ = st.Close()
	switch {
	case !out.Held:
		return t, line != "", "", nil
	case out.Waits == "":
		return t, line != "", domain.HeldScreen, nil
	}
	return t, line != "", out.Waits, nil
}

// ToolsListed tells the runner that the MCP client of the task's launch listed the moor tools, so it types the line it holds.
func (c *Control) ToolsListed(ctx context.Context, id domain.TaskID, launch string) error {
	t, err := c.deskOf(ctx, id)
	if err != nil {
		return err
	}
	st, err := c.openOn(ctx, t, wire.KindTermTools, wire.TermTools{Task: string(id), Launch: launch}, nil)
	if err != nil {
		return err
	}
	_ = st.Close()
	return nil
}

// Stop sends the stop effects of an outcome at once over the links this replica holds. A link held
// elsewhere gets the stop on its holder's next tick, which also repeats any stop sent here.
func (c *Control) Stop(ctx context.Context, effects []task.Effect) {
	for _, e := range effects {
		h, ok := c.held(e.Runner)
		if e.Kind != task.StopJob || !ok {
			continue
		}
		f := wire.Fence{Task: string(e.Task), Run: e.Run, Gen: e.Gen}
		if err := call(ctx, h.link, wire.KindTaskStop, wire.TaskStop{Fence: f}, nil); err != nil {
			h.log.Info("stop not sent, the next tick sends it", "task", e.Task, "err", err)
		}
	}
}
