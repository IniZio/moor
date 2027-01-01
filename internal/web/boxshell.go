package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxShells opens a fresh shell in one of a task's running Boxes on the replica that holds its link. Closing it ends
// the shell.
type BoxShells interface {
	BoxShell(ctx context.Context, id domain.TaskID, name domain.BoxName, s wire.Size) (io.ReadWriteCloser, error)
}

// boxShell serves GET /api/tasks/{id}/box-shell?box= to a person who may steer the task: a websocket on a shell of its
// own in the Box the query names, main when it names none, with binary messages for the terminal's bytes and text ones
// for a size or why the shell ended. A Box the task does not run is refused with why. When another replica holds the
// link, the connection hops there.
func (s *server) boxShell(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	if why := sightOf(r.Context()).Refusal(taskOf(r.Context()).Repo); why != "" {
		refusal(w, r, http.StatusForbidden, why)
		return
	}
	holder, here, err := s.boxHolder(r.Context(), id, r.URL.Query().Get("box"))
	if err == nil && !here {
		err = s.hop(w, r, holder, "/internal/box-shell/"+string(id))
	}
	if err != nil || here {
		s.shell(w, r, id, err, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

func (s *server) localBoxShell(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	_, here, err := s.deps.Terms.TermHolder(r.Context(), id)
	if err == nil && !here {
		err = errMovedOff
	}
	s.shell(w, r, id, err, &websocket.AcceptOptions{InsecureSkipVerify: true})
}

// shell serves one shell on the replica that holds the link and carries bytes both ways until either end goes.
func (s *server) shell(w http.ResponseWriter, r *http.Request, id domain.TaskID, routeErr error, opts *websocket.AcceptOptions) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(time.Time{}), rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(maxMessage)
	if routeErr != nil {
		s.shellEnd(r.Context(), c, id, routeErr)
		return
	}
	q := r.URL.Query()
	name, err := domain.ParseBoxName(q.Get("box"))
	if err != nil {
		s.shellEnd(r.Context(), c, id, &wire.Error{Code: wire.CodeRefused, Msg: err.Error()})
		return
	}
	st, err := s.deps.Shells.BoxShell(r.Context(), id, name, wire.Size{Cols: side(q.Get("cols"), 80), Rows: side(q.Get("rows"), 24)})
	if err != nil {
		s.shellEnd(r.Context(), c, id, err)
		return
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		if termOut(ctx, c, st) {
			_ = writeText(ctx, c, termEnded{Ended: "the shell ended"})
			_ = c.Close(websocket.StatusNormalClosure, "")
		}
	}()
	go ping(ctx, c)
	var in io.Writer = st
	if domain.IsHeldBox(id) && s.deps.HeldBoxes != nil {
		in = usedWriter{w: st, used: func() { s.deps.HeldBoxes.BoxUsed(ctx, id) }}
	}
	shellIn(ctx, c, in)
}

// boxHolder says where the task's Box asked is served, here or at the holder another replica named, and refuses a Box
// that does not run with why.
func (s *server) boxHolder(ctx context.Context, id domain.TaskID, asked string) (string, bool, error) {
	holder, here, err := s.deps.Terms.TermHolder(ctx, id)
	if err == nil {
		err = s.runsBox(ctx, id, asked)
	}
	return holder, here, err
}

// runsBox refuses, with why, a shell in a Box the task's rows do not tell as running. An empty name is main. A held
// Box's key is asked of its own row, which has main alone.
func (s *server) runsBox(ctx context.Context, id domain.TaskID, asked string) error {
	name, err := domain.ParseBoxName(asked)
	if err != nil {
		return &wire.Error{Code: wire.CodeRefused, Msg: err.Error()}
	}
	if domain.IsHeldBox(id) {
		return s.heldRuns(ctx, id, name)
	}
	rows, err := s.eventsAfter(ctx, id, 0)
	if err != nil {
		return err
	}
	if why := shellRefusal(domain.BoxStatesOf(rows), name); why != "" {
		return &wire.Error{Code: wire.CodeRefused, Msg: why}
	}
	return nil
}

// heldRuns refuses, with why, the screen or a shell of the held Box of key unless it runs: one asleep says Start wakes
// it, so the tab says so at once rather than wait on a Box that is not there.
func (s *server) heldRuns(ctx context.Context, key domain.TaskID, name domain.BoxName) error {
	b, ok := s.heldBox(ctx, key)
	switch {
	case !ok || b.State == domain.HeldBoxDeleted:
		return &wire.Error{Code: wire.CodeRefused, Msg: "this Box is gone"}
	case name != domain.MainBox:
		return &wire.Error{Code: wire.CodeRefused, Msg: fmt.Sprintf("Box %s has no Box %s", b.Name, name)}
	case b.State != domain.HeldBoxRunning:
		return &wire.Error{Code: wire.CodeRefused, Msg: heldAsleepWords(b)}
	}
	return nil
}

// heldAsleepWords is why the held Box b shows no screen or shell now: asleep, which Start wakes, or what else it is.
func heldAsleepWords(b domain.Box) string {
	if b.State == domain.HeldBoxAsleep {
		return fmt.Sprintf("Box %s is asleep, Start wakes it", b.Name)
	}
	return strings.TrimSuffix(heldNotRunning(b), ".")
}

// msgNotMaker is the refusal of a shell in, or a take-over of, a held Box to anyone but its maker.
const msgNotMaker = "Only the person who made this Box can open a shell in it or take over its screen."

// heldShell serves GET /api/boxes/{ref}/shell to the maker of the held Box ref names: a websocket on a shell of its own
// in the Box, as a task's Box tab opens one. Anyone else is refused before the upgrade; a Box that does not run is told
// as the shell's end. When another replica holds the link, the connection hops there.
func (s *server) heldShell(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.seenHeld(ctx, chi.URLParam(r, "ref"))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		serverError(w, r, err)
		return
	case b.Allows(personOf(ctx), domain.ActEnter) != nil:
		refuse(w, r, http.StatusForbidden, msgNotMaker)
		return
	}
	holder, here, err := s.boxHolder(ctx, b.Key, string(domain.MainBox))
	if err == nil && !here {
		err = s.hop(w, r, holder, "/internal/box-shell/"+string(b.Key))
	}
	if err != nil || here {
		s.shell(w, r, b.Key, err, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// seenHeld is the held Box the signed-in person names by ref: any listed Box by its id, or their own by its name, and
// domain.ErrNotFound for none.
func (s *server) seenHeld(ctx context.Context, ref string) (domain.Box, error) {
	all, err := s.heldBoxes(ctx)
	if err != nil {
		return domain.Box{}, err
	}
	id, _ := strconv.ParseInt(ref, 10, 64)
	me := personOf(ctx)
	i := slices.IndexFunc(all, func(b domain.Box) bool { return b.ID == id || b.Owner == me && string(b.Name) == ref })
	if i < 0 {
		return domain.Box{}, domain.ErrNotFound
	}
	return all[i], nil
}

// usedWriter tells used of each write that carried bytes: a person's keys going into a held Box are its use.
type usedWriter struct {
	w    io.Writer
	used func()
}

func (u usedWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		u.used()
	}
	return u.w.Write(p) //nolint:wrapcheck // the shell's own end
}

// shellIn passes the browser's keys and sizes to the shell until either end goes.
func shellIn(ctx context.Context, c *websocket.Conn, st io.Writer) {
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			resize(st, b)
		} else if keysIn(st, b) != nil {
			return
		}
	}
}

// The Box strip's reasons for no shell beside the runner's own: a task that has not started, and a Box the portal cannot
// reach, whatever the cause.
const (
	boxNotYet      = "the Box has not started yet"
	boxUnreachable = "the Box cannot be reached"
)

// shellEnd tells the browser why there is no shell: the runner's reason, such as a Box that is stopped, else that the
// task has not started, which comes back by itself, or that the Box cannot be reached.
func (s *server) shellEnd(ctx context.Context, c *websocket.Conn, id domain.TaskID, err error) {
	st, ok := s.stateOf(ctx, id)
	_ = writeText(ctx, c, shellNotice(st, ok, err))
	_ = c.Close(websocket.StatusNormalClosure, "")
}

// shellNotice is why the Box strip has no shell, by err and the task's state st, read when ok.
func shellNotice(st domain.State, ok bool, err error) any {
	var we *wire.Error
	switch {
	case errors.Is(err, domain.ErrLinkMoving):
		return termReconnecting{Reconnecting: true}
	case errors.As(err, &we) && we.Code == wire.CodeRefused && we.Msg != wire.NoLaunch:
		return termEnded{Ended: we.Msg}
	case ok && st.NotStarted():
		return termEnded{Ended: boxNotYet, NotYet: true}
	}
	return termEnded{Ended: boxUnreachable}
}
