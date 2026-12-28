package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// Terminals reaches a task's session over its machine's link. TermHolder says whether this replica
// holds that link, and if not, the holder another replica named for itself.
type Terminals interface {
	TermHolder(ctx context.Context, id domain.TaskID) (holder string, here bool, err error)
	TermAttach(ctx context.Context, id domain.TaskID, a wire.TermAttach) (io.ReadWriteCloser, error)
	Screen(ctx context.Context, id domain.TaskID, lines int) (string, error)
	// Type says what the line waits for when the runner held it, domain.HeldStart or domain.HeldScreen, empty when it
	// went in. line names a person's line, which the runner notes by it once it went in.
	Type(ctx context.Context, id domain.TaskID, text, line string) (string, error)
	// TypeHeld types a person's held line as Type does, and notes it out when it went in at once, which the runner
	// does not.
	TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error)
	// ToolsListed tells the runner that the MCP client of the task's launch listed the moor tools.
	ToolsListed(ctx context.Context, id domain.TaskID, launch string) error
}

const (
	historyLines = 1000
	pingEvery    = 30 * time.Second
	// closeSeatTaken closes a connection whose steering seat another connection took. The browser
	// attaches again to watch.
	closeSeatTaken websocket.StatusCode = 4002
	maxMessage                          = 1 << 20
	maxSide                             = 1000
)

type termEnded struct {
	Ended string `json:"ended"`
	// NotYet says the task has not started: no new shell is offered, one opens by itself once it has.
	NotYet bool `json:"notYet,omitempty"`
}

// termReconnecting tells the browser the session is there and its machine's link is moving, as during a deploy, so it
// attaches again.
type termReconnecting struct {
	Reconnecting bool `json:"reconnecting"`
}

type termSize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

func taskID(r *http.Request) domain.TaskID { return domain.TaskID(chi.URLParam(r, "id")) }

// terminal serves GET /api/tasks/{id}/terminal. The websocket checks the Origin against the host or a
// trusted origin. When another replica holds the link, the connection hops there.
func (s *server) terminal(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	if r.URL.Query().Get("mode") == conversation.SeatSteer {
		if why := sightOf(r.Context()).Refusal(taskOf(r.Context()).Repo); why != "" {
			refusal(w, r, http.StatusForbidden, why)
			return
		}
	}
	holder, here, err := s.deps.Terms.TermHolder(r.Context(), id)
	if err == nil && !here {
		err = s.hop(w, r, holder, "/internal/terminal/"+string(id))
	}
	if err != nil || here {
		s.relay(w, r, id, err, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// relay serves one terminal connection on the replica that holds the link: it takes a seat, attaches
// to the session and carries bytes both ways until either end goes.
func (s *server) relay(w http.ResponseWriter, r *http.Request, id domain.TaskID, routeErr error, opts *websocket.AcceptOptions) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(time.Time{}), rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(maxMessage)
	if routeErr != nil {
		s.end(r.Context(), c, id, routeErr)
		return
	}
	steer := r.URL.Query().Get("mode") == conversation.SeatSteer
	person := personOf(r.Context())
	v := s.deps.Keyboard.Join(id, person, s.namesOf(r.Context(), person).label(person), steer)
	defer s.talk.Leave(r.Context(), id, v)
	st, err := s.deps.Terms.TermAttach(r.Context(), id, attachOf(r.URL.Query(), steer))
	if err != nil {
		s.end(r.Context(), c, id, err)
		return
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		if termOut(ctx, c, st) {
			_ = writeText(ctx, c, termEnded{Ended: agentEnded})
			_ = c.Close(websocket.StatusNormalClosure, "")
		}
	}()
	go func() { defer cancel(); tellSeat(ctx, c, v) }()
	go ping(ctx, c)
	s.termIn(ctx, c, st, id, v)
}

func attachOf(q url.Values, steer bool) wire.TermAttach {
	a := wire.TermAttach{Mode: wire.TermObserve, Cols: side(q.Get("cols"), 80), Rows: side(q.Get("rows"), 24), History: historyLines}
	if steer {
		a.Mode = wire.TermWrite
	}
	return a
}

func side(v string, fallback uint16) uint16 {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxSide {
		return fallback
	}
	return uint16(n)
}

// The agent strip's reasons for no terminal: a task that has not started, a terminal that ended, with its task or on
// its own, and one the portal cannot reach while the task runs, whatever the cause.
const (
	agentNotYet      = "the agent has not started yet"
	agentEnded       = "the agent's terminal has ended"
	agentUnreachable = "the agent's terminal cannot be reached"
)

// end tells the browser why there is no terminal and closes the connection.
func (s *server) end(ctx context.Context, c *websocket.Conn, id domain.TaskID, err error) {
	st, ok := s.stateOf(ctx, id)
	_ = writeText(ctx, c, agentNotice(st, ok, err))
	_ = c.Close(websocket.StatusNormalClosure, "")
}

// agentNotice is why the agent strip has no terminal, by err and the task's state st, read when ok.
func agentNotice(st domain.State, ok bool, err error) any {
	switch {
	case errors.Is(err, domain.ErrLinkMoving):
		return termReconnecting{Reconnecting: true}
	case ok && notStarted(st):
		return termEnded{Ended: agentNotYet}
	case ok && (!st.Live() || st == domain.Delivering):
		return termEnded{Ended: agentEnded}
	}
	return termEnded{Ended: agentUnreachable}
}

// stateOf is the task's state, false when it cannot be read.
func (s *server) stateOf(ctx context.Context, id domain.TaskID) (domain.State, bool) {
	t, err := s.deps.Tasks.Load(ctx, id)
	return t.State, err == nil
}

// notStarted says a task in st has no desk yet: it is queued or starting.
func notStarted(st domain.State) bool { return st == domain.Queued || st == domain.Starting }

func writeText(ctx context.Context, c *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err //nolint:wrapcheck // only a notice the caller drops
	}
	return c.Write(ctx, websocket.MessageText, b) //nolint:wrapcheck // the caller drops a dead connection
}

// termOut sends the terminal's output to the browser until the stream ends. It says whether the terminal exited.
func termOut(ctx context.Context, c *websocket.Conn, st io.Reader) bool {
	for {
		kind, b, err := wire.ReadTerm(st)
		switch {
		case err != nil:
			return false
		case kind == wire.TermExit:
			return true
		case kind == wire.TermOut:
			if c.Write(ctx, websocket.MessageBinary, b) != nil {
				return false
			}
		}
	}
}

// tellSeat sends each seat notice, and closes the connection once another one takes its seat.
func tellSeat(ctx context.Context, c *websocket.Conn, v *conversation.Viewer) {
	for {
		select {
		case n := <-v.Notices:
			if writeText(ctx, c, n) != nil {
				return
			}
		case <-v.Dropped:
			_ = c.Close(closeSeatTaken, "another connection took the keyboard")
			return
		case <-ctx.Done():
			return
		}
	}
}

func ping(ctx context.Context, c *websocket.Conn) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if c.Ping(ctx) != nil {
				return
			}
		}
	}
}

// termIn passes the seat holder's keys and size to the session and drops a watcher's. The first key
// is a steer, and a task that cannot be steered gets none.
func (s *server) termIn(ctx context.Context, c *websocket.Conn, st io.Writer, id domain.TaskID, v *conversation.Viewer) {
	steered := false
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		if s.deps.Keyboard.Steering(id, v) && s.pass(ctx, st, id, typ, b, &steered) != nil {
			return
		}
	}
}

// pass gives the session one message from the seat holder: a size, or keys once the task took a steer. What the
// browser's terminal answers by itself is dropped: it is no typing, and the desk's terminal answers the session. The
// mouse, such as a wheel over an agent that tracks it, is passed without a steer, so a scroll never reopens the task.
func (s *server) pass(ctx context.Context, st io.Writer, id domain.TaskID, typ websocket.MessageType, b []byte, steered *bool) error {
	if typ == websocket.MessageText {
		resize(st, b)
		return nil
	}
	if terminalReply(b) {
		return nil
	}
	if !*steered && !mouseReport(b) {
		out, err := s.deps.Act.Steer(ctx, id)
		if err != nil {
			return nil
		}
		*steered = true
		s.wokenHere(ctx, id, out)
	}
	if !mouseReport(b) {
		s.deps.Keyboard.Keys(id, b)
	}
	return keysIn(st, b)
}

// wokenHere notes on task id that the steer out, of a key in its terminal, woke it, and who holds the keyboard: the
// rows of a wake say a message woke it, and no message row follows a key. A steer that woke nothing notes nothing.
func (s *server) wokenHere(ctx context.Context, id domain.TaskID, out task.Outcome) {
	if s.deps.Notes == nil || !task.Woke(out) {
		return
	}
	by, name := s.deps.Keyboard.Holder(id)
	note := "Woken from the terminal by " + cmp.Or(name, string(by), "a person") + "."
	if _, err := s.deps.Notes.RecordNote(context.WithoutCancel(ctx), id, note); err != nil {
		slog.WarnContext(ctx, "note a wake from the terminal", "task", id, "err", err)
	}
}

func resize(st io.Writer, b []byte) {
	var sz termSize
	if json.Unmarshal(b, &sz) != nil || sz.Cols < 1 || sz.Rows < 1 || sz.Cols > maxSide || sz.Rows > maxSide {
		return
	}
	_ = wire.WriteTerm(st, wire.TermResize, wire.Size{Cols: uint16(sz.Cols), Rows: uint16(sz.Rows)}.Bytes())
}

func keysIn(st io.Writer, b []byte) error {
	for len(b) > 0 {
		n := min(len(b), wire.MaxTermFrame)
		if err := wire.WriteTerm(st, wire.TermIn, b[:n]); err != nil {
			return err //nolint:wrapcheck // the caller only stops on it
		}
		b = b[n:]
	}
	return nil
}
