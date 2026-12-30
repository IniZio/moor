package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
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

var sshName = regexp.MustCompile(`^t([1-9][0-9]*)(?:-(.+))?$`)

// parseSSHName reads t<task>, the task's first Box, or t<task>-<box>, with or without .moor after it.
func parseSSHName(name string) (domain.TaskID, domain.BoxName, bool) {
	m := sshName.FindStringSubmatch(strings.TrimSuffix(name, ".moor"))
	if m == nil {
		return "", "", false
	}
	box, err := domain.ParseBoxName(m[2])
	if err != nil {
		return "", "", false
	}
	return domain.TaskID(m[1]), box, true
}

// boxSSH serves GET /api/ssh/{name}?key= to a person who may open a shell in the Box the name gives, as the Box tab's
// shell asks: a websocket carrying the SSH connection's bytes to the Box's own SSH server. Every refusal comes before
// the upgrade as a status and one line, and a name that is no Box reads the same as one the person may not enter.
// When another replica holds the link, the connection hops there.
func (s *server) boxSSH(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	noBox := "no Box " + name + ", or you may not enter it"
	id, box, ok := parseSSHName(name)
	if !ok {
		http.Error(w, noBox, http.StatusNotFound)
		return
	}
	sight := sightOf(r.Context())
	t, err := s.loadSeen(r.Context(), sight, id)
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

func (s *server) localBoxSSH(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	box, err := domain.ParseBoxName(chi.URLParam(r, "box"))
	if err == nil {
		_, here, herr := s.deps.Terms.TermHolder(r.Context(), id)
		if err = herr; err == nil && !here {
			err = errMovedOff
		}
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
	_, _ = io.Copy(st, conn)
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
