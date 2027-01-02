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
// keys, on the replica that holds its link. Closing it ends the connection. With resume the stream reaches the Box's ssh
// relay where its runner can, and the SSH server itself elsewhere.
type BoxSSHs interface {
	BoxSSH(ctx context.Context, id domain.TaskID, name domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error)
}

// sshMessage bounds one websocket message of a carried SSH connection; the carrier sends at most 32 KiB in one.
const sshMessage = 1 << 20

// boxSSH serves GET /api/ssh/{name}?key=[&resume=1] to a person who may open a shell in the Box the name gives, as the Box tab's
// shell asks: a websocket carrying the SSH connection's bytes to the Box's own SSH server. Every refusal comes before
// the upgrade as a status and one line, and a name that is no Box reads the same as one the person may not enter.
// When another replica holds the link, the connection hops there.
func (s *server) boxSSH(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	door, err := s.enterable(r.Context(), name)
	var refusal domain.BoxRefusal
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, noBoxWords(name), http.StatusNotFound)
		return
	case errors.As(err, &refusal):
		http.Error(w, string(refusal), http.StatusConflict)
		return
	case err != nil:
		serverError(w, r, err)
		return
	case door.held != nil:
		s.heldSSH(w, r, *door.held)
		return
	}
	here, err := s.sshLink(w, r, door, func() (string, bool, error) { return s.boxHolder(r.Context(), door.id, string(door.box)) })
	if err != nil {
		s.sshRefused(w, r, door.id, err)
		return
	}
	if here {
		s.sshHere(w, r, door.id, door.box, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// sshLink looks with find for the link the door's Box is entered over, waiting while its host restarts, and hops the
// connection when another replica holds it.
func (s *server) sshLink(w http.ResponseWriter, r *http.Request, door boxDoor, find func() (string, bool, error)) (here bool, err error) {
	liftDeadlines(w)
	err = s.whileRelinking(r.Context(), func(err error) bool { return s.relinking(r.Context(), door.id, err) }, func() error {
		var holder string
		if holder, here, err = find(); err != nil || here {
			return err
		}
		return s.hop(w, r, holder, "/internal/box-ssh/"+string(door.id)+"/"+string(door.box))
	})
	return here, err
}

// boxDoor is the Box a name as ssh takes it reaches: a task's Box by the task's id, or the person's own held Box, which
// is under its key in main.
type boxDoor struct {
	id   domain.TaskID
	box  domain.BoxName
	held *domain.Box
}

// noBoxWords is the one refusal for a name that is no Box, or one the person may not enter.
func noBoxWords(name string) string { return "no Box " + name + ", or you may not enter it" }

// enterable is the Box the signed-in person reaches by name as ssh reads it, and whether they may: domain.ErrNotFound
// for a name that is no Box or one they may not enter, and a domain.BoxRefusal for their own held Box that neither runs nor
// sleeps. Every door that takes such a name asks it here.
func (s *server) enterable(ctx context.Context, name string) (boxDoor, error) {
	to, ok := domain.ParseSSHName(name)
	if !ok {
		return boxDoor{}, domain.ErrNotFound
	}
	if to.Task == "" {
		b, err := s.heldBoxNamed(ctx, personOf(ctx), to.Box)
		switch {
		case err != nil:
			return boxDoor{}, err
		case b.State != domain.HeldBoxRunning && b.State != domain.HeldBoxAsleep:
			return boxDoor{}, domain.BoxRefusal(heldNotRunning(b))
		}
		return boxDoor{id: b.Key, box: domain.MainBox, held: &b}, nil
	}
	sight := sightOf(ctx)
	t, err := s.loadSeen(ctx, sight, to.Task)
	switch {
	case err == nil && sight.Refusal(t.Repo) != "":
		return boxDoor{}, domain.ErrNotFound
	case err != nil:
		return boxDoor{}, err
	}
	return boxDoor{id: to.Task, box: to.Box}, nil
}

// heldSSH carries the connection into the held Box b the signed-in person may enter, on the replica that holds its
// host's link, which wakes it first when it is asleep. A wake refused or a host away says so in one sentence.
func (s *server) heldSSH(w http.ResponseWriter, r *http.Request, b domain.Box) {
	ctx := r.Context()
	here, err := s.sshLink(w, r, boxDoor{id: b.Key, box: domain.MainBox}, func() (string, bool, error) { return s.deps.Terms.TermHolder(ctx, b.Key) })
	if err == nil && here && b.State == domain.HeldBoxAsleep {
		err = s.deps.HeldBoxes.WakeBox(ctx, b.Key)
	}
	switch code, why := s.heldUnreachable(ctx, b, err); {
	case code != 0:
		http.Error(w, why, code)
	case err != nil:
		s.sshRefused(w, r, b.Key, err)
	case here:
		s.sshHere(w, r, b.Key, domain.MainBox, &websocket.AcceptOptions{OriginPatterns: s.originHosts})
	}
}

// heldUnreachable is the status and sentence for why a wake of, or a connection into, the held Box b failed with err, and
// zero for an error it has no sentence for.
func (s *server) heldUnreachable(ctx context.Context, b domain.Box, err error) (int, string) {
	var refusal domain.BoxRefusal
	switch {
	case errors.As(err, &refusal):
		return http.StatusConflict, string(refusal)
	case errors.Is(err, domain.ErrNoSession):
		host := cmp.Or(s.hostNames(ctx)[b.Host], string(b.Host))
		if m, ok := s.hostOf(ctx, b.Host); ok && m.Relinks(s.now()) {
			return http.StatusServiceUnavailable, fmt.Sprintf("Box %s cannot be entered yet, since its host %s is restarting. Try again in a minute.", b.Name, host)
		}
		return http.StatusServiceUnavailable, fmt.Sprintf("Box %s cannot be entered now, since its host %s is away.", b.Name, host)
	}
	return 0, ""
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
	q := r.URL.Query()
	key := q.Get("key")
	if !wire.SSHKey(key) {
		http.Error(w, "the request carries no ssh-ed25519 public key", http.StatusBadRequest)
		return
	}
	st, err := s.deps.SSH.BoxSSH(r.Context(), id, box, key, q.Get("resume") == "1")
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
	defer s.openedSSH(r.Context(), id, box)()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go s.usedWhileOpen(ctx, id)
	c.SetReadLimit(sshMessage)
	conn := websocket.NetConn(r.Context(), c, websocket.MessageBinary)
	go func() {
		_, _ = io.Copy(conn, st)
		_ = conn.Close()
	}()
	_, _ = io.Copy(st, conn)
}

// useEvery is how often an open connection into a held Box notes its use, as often as the Box writes one. It is well
// under the shortest sleep_after, domain.MinSleepAfter, so a Box with a connection open never goes a sleep_after unused.
const useEvery = time.Minute

// usedWhileOpen notes a use of the held Box id at once and then every useEvery until ctx ends with the connection, so a
// Box stays awake while anyone has ssh or a shell open into it, as Coder's workspaces do. A task's Box notes none.
func (s *server) usedWhileOpen(ctx context.Context, id domain.TaskID) {
	if !domain.IsHeldBox(id) || s.deps.HeldBoxes == nil {
		return
	}
	s.deps.HeldBoxes.BoxUsed(ctx, id)
	t := time.NewTicker(cmp.Or(s.cfg.UseEvery, useEvery))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if ctx.Err() != nil {
				return
			}
			s.deps.HeldBoxes.BoxUsed(ctx, id)
		}
	}
}

// openedSSH records the signed-in person's connection under the seat key of the Box id reaches, so a task in a held Box
// and the Box itself list the same people. The func it returns ends the record.
func (s *server) openedSSH(ctx context.Context, id domain.TaskID, box domain.BoxName) func() {
	p := personOf(ctx)
	return s.sshOpen.Open(s.seatKeyOf(ctx, id), p, s.namesOf(ctx, p).label(p), box)
}

// openedShell is openedSSH for a Shell tab.
func (s *server) openedShell(ctx context.Context, id domain.TaskID, box domain.BoxName) func() {
	p := personOf(ctx)
	return s.sshOpen.OpenShell(s.seatKeyOf(ctx, id), p, s.namesOf(ctx, p).label(p), box)
}

// sshRefused answers why there is no connection, in the one line moor ssh shows.
func (s *server) sshRefused(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	var we *wire.Error
	st, ok := s.stateOf(r.Context(), id)
	code, why := http.StatusBadGateway, boxUnreachable
	switch {
	case errors.Is(err, domain.ErrLinkMoving):
		w.Header().Set(relinkHeader, "1")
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
