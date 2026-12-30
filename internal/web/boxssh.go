package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxSSHs joins a stream to the SSH server of one of a task's running Boxes, with a person's key among its authorised
// keys, on the replica that holds its link. Closing it ends the connection.
type BoxSSHs interface {
	BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string) (io.ReadWriteCloser, error)
}

// sshMessage bounds one websocket message of a carried SSH connection; the carrier sends at most 32 KiB in one.
const sshMessage = 1 << 20

// boxSSH serves GET /api/ssh/{name}?key= to a person who may open a shell in the Box the name gives, as the Box tab's
// shell asks: a websocket carrying the SSH connection's bytes to the Box's own SSH server. Every refusal comes before
// the upgrade as a status and one line, and a name that is no Box reads the same as one the person may not enter.
// When another replica holds the link, the connection hops there.
func (s *server) boxSSH(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	noBox := "no Box " + name + ", or you may not enter it"
	to, ok := domain.ParseSSHName(name)
	switch {
	case !ok:
		http.Error(w, noBox, http.StatusNotFound)
		return
	case to.Task == "":
		s.heldSSH(w, r, to.Box, noBox)
		return
	}
	id, box := to.Task, to.Box
	sight := sightOf(r.Context())
	t, err := s.loadSeen(r.Context(), sight, id)
	if err == nil {
		err = s.entersTaskBox(r.Context(), personOf(r.Context()), t)
	}
	switch {
	case errors.Is(err, domain.ErrNotFound) || (err == nil && sight.Refusal(t.Repo) != ""):
		http.Error(w, noBox, http.StatusNotFound)
		return
	case err != nil:
		serverError(w, r, err)
		return
	}
	holder, here, err := s.boxHolder(r.Context(), id, string(box))
	if err == nil && !here {
		err = s.hop(w, r, holder, "/internal/box-ssh/"+string(id)+"/"+string(box))
	}
	if err != nil {
		s.sshRefused(w, r, id, err)
		return
	}
	if here {
		s.sshHere(w, r, id, box, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// heldSSH carries the connection into the signed-in person's held Box name, on the replica that holds its host's link,
// which wakes it first when it is asleep. Only a running or asleep Box is entered; any other state, a wake refused or a
// host away says so in one sentence.
func (s *server) heldSSH(w http.ResponseWriter, r *http.Request, name domain.BoxName, noBox string) {
	ctx := r.Context()
	b, err := s.heldBoxNamed(ctx, personOf(ctx), name)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, noBox, http.StatusNotFound)
		return
	case err != nil:
		serverError(w, r, err)
		return
	case b.State != domain.HeldBoxRunning && b.State != domain.HeldBoxAsleep:
		http.Error(w, heldNotRunning(b), http.StatusConflict)
		return
	}
	holder, here, err := s.deps.Terms.TermHolder(ctx, b.Key)
	switch {
	case err == nil && !here:
		err = s.hop(w, r, holder, "/internal/box-ssh/"+string(b.Key)+"/"+string(domain.MainBox))
	case err == nil && b.State == domain.HeldBoxAsleep:
		err = s.deps.HeldBoxes.WakeBox(ctx, b.Key)
	}
	var refusal domain.BoxRefusal
	switch {
	case errors.As(err, &refusal):
		http.Error(w, string(refusal), http.StatusConflict)
	case errors.Is(err, domain.ErrNoSession):
		host := cmp.Or(s.hostNames(ctx)[b.Host], string(b.Host))
		http.Error(w, fmt.Sprintf("Box %s cannot be entered now, since its host %s is away.", b.Name, host), http.StatusServiceUnavailable)
	case err != nil:
		s.sshRefused(w, r, b.Key, err)
	case here:
		s.sshHere(w, r, b.Key, domain.MainBox, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// heldBoxNamed is by's held Box of name that by may enter, domain.ErrNotFound for none.
func (s *server) heldBoxNamed(ctx context.Context, by domain.Person, name domain.BoxName) (domain.Box, error) {
	if s.deps.HeldBoxes == nil {
		return domain.Box{}, domain.ErrNotFound
	}
	all, err := s.deps.HeldBoxes.AllBoxes(ctx)
	if err != nil {
		return domain.Box{}, fmt.Errorf("find Box %s: %w", name, err)
	}
	i := slices.IndexFunc(all, func(b domain.Box) bool {
		return b.Owner == by && b.Name == name && b.State != domain.HeldBoxDeleted && b.Allows(by, domain.ActEnter) == nil
	})
	if i < 0 {
		return domain.Box{}, domain.ErrNotFound
	}
	return all[i], nil
}

// heldNotRunning is why a held Box that does not run cannot be entered.
func heldNotRunning(b domain.Box) string {
	switch b.State {
	case domain.HeldBoxCreating:
		return fmt.Sprintf("Box %s is still being made, so it cannot be entered yet.", b.Name)
	case domain.HeldBoxFailed:
		return fmt.Sprintf("Box %s failed and cannot be entered: %s", b.Name, b.Reason)
	case domain.HeldBoxRunning, domain.HeldBoxAsleep, domain.HeldBoxStopped, domain.HeldBoxDeleted:
	}
	return fmt.Sprintf("Box %s is %s and cannot be entered now.", b.Name, b.State)
}

func (s *server) localBoxSSH(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	box, err := domain.ParseBoxName(chi.URLParam(r, "box"))
	if err == nil {
		_, here, herr := s.deps.Terms.TermHolder(r.Context(), id)
		if err = herr; err == nil && !here {
			err = errMovedOff
		}
	}
	if err == nil && domain.IsHeldBox(id) && s.deps.HeldBoxes != nil {
		err = s.deps.HeldBoxes.WakeBox(r.Context(), id)
	}
	var refusal domain.BoxRefusal
	if errors.As(err, &refusal) {
		http.Error(w, string(refusal), http.StatusConflict)
		return
	}
	if err != nil {
		s.sshRefused(w, r, id, err)
		return
	}
	s.sshHere(w, r, id, box, &websocket.AcceptOptions{InsecureSkipVerify: true})
}

// sshHere opens the stream on the runner, then upgrades and carries bytes both ways until either end goes.
func (s *server) sshHere(w http.ResponseWriter, r *http.Request, id domain.TaskID, box domain.BoxName, opts *websocket.AcceptOptions) {
	key := r.URL.Query().Get("key")
	if !wire.SSHKey(key) {
		http.Error(w, "the request carries no ssh-ed25519 public key", http.StatusBadRequest)
		return
	}
	st, err := s.deps.SSH.BoxSSH(r.Context(), id, box, key)
	if err != nil {
		s.sshRefused(w, r, id, err)
		return
	}
	defer func() { _ = st.Close() }()
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(time.Time{}), rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, opts)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(sshMessage)
	conn := websocket.NetConn(r.Context(), c, websocket.MessageBinary)
	go func() {
		_, _ = io.Copy(conn, st)
		_ = conn.Close()
	}()
	var in io.Reader = conn
	if domain.IsHeldBox(id) && s.deps.HeldBoxes != nil {
		in = usedReader{r: conn, used: func() { s.deps.HeldBoxes.BoxUsed(r.Context(), id) }}
	}
	_, _ = io.Copy(st, in)
}

// usedReader tells used of each read that brought bytes: a person's bytes going into a held Box are its use.
type usedReader struct {
	r    io.Reader
	used func()
}

func (u usedReader) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if n > 0 {
		u.used()
	}
	return n, err //nolint:wrapcheck // the copy reads the connection's own end
}

// sshRefused answers why there is no connection, in the one line moor ssh shows.
func (s *server) sshRefused(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	var we *wire.Error
	st, ok := s.stateOf(r.Context(), id)
	code, why := http.StatusBadGateway, boxUnreachable
	switch {
	case errors.Is(err, domain.ErrLinkMoving):
		code, why = http.StatusServiceUnavailable, "the host of this Box is offline"
	case errors.Is(err, domain.ErrOldRunner):
		code, why = http.StatusConflict, "the host of this Box runs a runner too old to carry ssh"
	case errors.As(err, &we) && we.Code == wire.CodeRefused && we.Msg != wire.NoLaunch:
		code, why = http.StatusConflict, we.Msg
	case ok && st.NotStarted():
		code, why = http.StatusConflict, boxNotYet
	case ok && !st.Live():
		code, why = http.StatusGone, fmt.Sprintf("task %s has ended", id)
	}
	if code == http.StatusBadGateway {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	http.Error(w, why, code)
}
