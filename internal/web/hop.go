package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// relinkHeader marks a hop target's answer that the runner's link is not there, which the replica that hopped may wait
// out.
const relinkHeader = "X-Moor-Relink"

// peerPerson carries the signed-in person on a hop between replicas, beside the shared secret.
const peerPerson = "X-Moor-Person"

const (
	maxScreenLines = 10000
	maxTyped       = 64 << 10
)

// noDeadline lifts the server's read and write timeouts from a connection that lives as long as a
// terminal does.
var noDeadline time.Time

// hostsOf turns trusted origins into the host patterns the websocket's Origin check takes.
func hostsOf(origins []string) []string {
	var hosts []string
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

var errMoved = errors.New("the link moved off that replica")

// errAnswerLost is a hop that reached the other replica, which may have done what was asked, and lost its answer.
var errAnswerLost = errors.New("the answer was lost")

// errMovedOff is a hop target that no longer holds the link it was sent for.
var errMovedOff = fmt.Errorf("the link moved off this replica: %w", domain.ErrLinkMoving)

// errNoPeer is a link another replica holds and this one cannot reach, in words a person reads.
var errNoPeer = fmt.Errorf("%w: %w", conversation.Refusal("another portal replica holds the link and this one cannot reach it"), domain.ErrNoSession)

// internalRoutes are the hop targets another replica calls with the shared secret. They sit outside
// the person and cross-origin checks, which the replica the browser reached already made.
func (s *server) internalRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.peer)
		r.Get("/internal/terminal/{id}", s.localTerminal)
		if s.deps.Shells != nil {
			r.Get("/internal/box-shell/{id}", s.localBoxShell)
		}
		if s.deps.SSH != nil {
			r.Get("/internal/box-ssh/{id}/{box}", s.localBoxSSH)
		}
		r.Get("/internal/terminal/{id}/screen", s.local(s.screenHere))
		r.Get("/internal/terminal/{id}/keyboard", s.local(s.seatHere))
		r.Get("/internal/terminal/{id}/here", s.local(s.hereHere))
		r.Post("/internal/terminal/{id}/input", s.local(s.inputHere))
		r.Post("/internal/terminal/{id}/type", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(typeHopHeader, "1")
			s.local(s.typeHere)(w, r)
		})
	})
	s.boxRoutes(r)
	if s.deps.Forge != nil {
		r.With(s.replica).Post("/internal/forge/{id}/clone", s.local(s.forgeCloneHere))
	}
}

// peer admits a request that carries the secret the portal replicas share, as the person it names.
func (s *server) peer(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.cfg.InternalSecret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		name := strings.TrimSpace(r.Header.Get(peerPerson))
		if s.cfg.InternalSecret == "" || subtle.ConstantTimeCompare(got, want) != 1 || !goodPerson(name) {
			http.Error(w, "not a portal replica", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), personKey{}, domain.Person(name))))
	})
}

func goodPerson(name string) bool {
	return name != "" && len(name) <= maxPersonLen && !strings.ContainsFunc(name, unicode.IsControl)
}

// hop passes the request to the replica that holds the link, as the signed-in person. The reverse
// proxy carries a websocket upgrade as well as a plain request.
func (s *server) hop(w http.ResponseWriter, r *http.Request, holder, path string) error {
	u, err := url.Parse(holder)
	if s.cfg.InternalSecret == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errNoPeer
	}
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	person := personOf(r.Context())
	var failed error
	p := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.Out.URL = &url.URL{Scheme: u.Scheme, Host: u.Host, Path: path, RawQuery: pr.In.URL.RawQuery}
		pr.Out.Host = u.Host
		pr.Out.Header.Set("Authorization", "Bearer "+s.cfg.InternalSecret)
		if person != "" {
			pr.Out.Header.Set(peerPerson, string(person))
		}
	}, ModifyResponse: func(resp *http.Response) error {
		if resp.Header.Get(relinkHeader) != "" {
			return errMoved
		}
		return nil
	}, ErrorHandler: func(_ http.ResponseWriter, _ *http.Request, err error) { failed = err }}
	p.ServeHTTP(w, r)
	if failed != nil {
		return fmt.Errorf("the replica that holds the link did not answer: %w: %w", domain.ErrLinkMoving, hopFailure(failed))
	}
	return nil
}

// hopFailure marks err, why a hop failed, as errAnswerLost unless the other replica was never reached or did nothing.
func hopFailure(err error) error {
	var dial *net.OpError
	if errors.Is(err, errMoved) || errors.As(err, &dial) && dial.Op == "dial" {
		return err
	}
	return fmt.Errorf("%w: %w", errAnswerLost, err)
}

func (s *server) localTerminal(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	_, here, err := s.deps.Terms.TermHolder(r.Context(), id)
	if err == nil && !here {
		err = errMovedOff
	}
	s.relay(w, r, id, err, &websocket.AcceptOptions{InsecureSkipVerify: true})
}

// routed runs here when this replica holds the task's link, and hops to the one that does otherwise.
func (s *server) routed(sub string, here func(http.ResponseWriter, *http.Request, domain.TaskID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := taskID(r)
		holder, ok, err := s.deps.Terms.TermHolder(r.Context(), id)
		switch {
		case err != nil:
			s.termError(w, r, id, err)
		case ok:
			here(w, r, id)
		default:
			if err := s.hop(w, r, holder, "/internal/terminal/"+string(id)+sub); err != nil {
				s.termError(w, r, id, err)
			}
		}
	}
}

// local runs a hop target only while this replica still holds the link.
func (s *server) local(here func(http.ResponseWriter, *http.Request, domain.TaskID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := taskID(r)
		_, ok, err := s.deps.Terms.TermHolder(r.Context(), id)
		switch {
		case err != nil:
			s.termError(w, r, id, err)
		case !ok:
			s.termError(w, r, id, errMovedOff)
		default:
			here(w, r, id)
		}
	}
}

// termProblem words why a terminal call failed, with its status. Status 0 is a fault and 404 an unknown task, which
// the caller answers itself.
func (s *server) termProblem(ctx context.Context, id domain.TaskID, err error) (int, string) {
	if errors.Is(err, domain.ErrNotFound) {
		return http.StatusNotFound, ""
	}
	if b, ok := s.heldBox(ctx, id); ok && errors.Is(err, domain.ErrNoSession) {
		if b.State != domain.HeldBoxRunning && b.State != domain.HeldBoxAsleep {
			return http.StatusConflict, heldNotRunning(b)
		}
		return s.heldUnreachable(ctx, b, err)
	}
	if why := conversation.Why(ctx, s.deps.Tasks, id, err); why != "" {
		return http.StatusConflict, why
	}
	return 0, ""
}

// refuse answers a refusal as a toast to the message box, which swaps nothing, and as JSON to the terminal.
func refuse(w http.ResponseWriter, r *http.Request, status int, msg string) {
	if isHTMX(r) {
		toastRefused(w, r, status, msg)
		return
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *server) termError(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	switch status, msg := s.termProblem(r.Context(), id, err); status {
	case 0:
		serverError(w, r, err)
	case http.StatusNotFound:
		http.NotFound(w, r)
	default:
		if msg == conversation.RunnerReconnecting || status == http.StatusServiceUnavailable {
			w.Header().Set(relinkHeader, "1")
		}
		refuse(w, r, status, msg)
	}
}

// screenHere serves the session's screen as text, with lines of scrollback above it.
func (s *server) screenHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	lines, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || lines < 0 || lines > maxScreenLines {
		lines = 0
	}
	text, err := s.deps.Terms.Screen(r.Context(), id, lines)
	if err != nil {
		s.termError(w, r, id, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

// msgTypeSomething is the refusal of a line with nothing in it, or none that can be read.
const msgTypeSomething = "Type something to send."

// typedLine reads the line to type: a form field from the message box, or JSON from the terminal.
func typedLine(w http.ResponseWriter, r *http.Request) (string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTyped)
	if isHTMX(r) {
		if err := r.ParseForm(); err != nil {
			return "", fmt.Errorf("read the message form: %w", err)
		}
		text := r.PostForm.Get("text")
		if on := strings.Join(strings.Fields(r.PostForm.Get("on")), " "); on != "" && strings.TrimSpace(text) != "" {
			return "On " + on + ": " + text, nil
		}
		return text, nil
	}
	var in struct {
		Text string `json:"text"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return "", fmt.Errorf("read the typed line: %w", err)
	}
	return in.Text, nil
}

// inputHere types a line into the session from the steering seat: it is refused while someone else
// holds the seat, and on a done task past its keep window. The message box posts it as a form; only a done task's answers with a toast.
func (s *server) inputHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	text, ok := typedText(w, r)
	if !ok {
		return
	}
	out, held, err := s.talk.SayHere(r.Context(), id, personOf(r.Context()), text)
	if refusedSeat(w, r, err) {
		return
	}
	if err != nil {
		s.termError(w, r, id, err)
		return
	}
	if !held && toastDone(w, r, out.Task) {
		return
	}
	sentQuietly(w, r, held)
}

// typeHere types a line moor wrote that another replica sent, as TypeHere does, which keeps no message of it.
func (s *server) typeHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	text, ok := typedText(w, r)
	if !ok {
		return
	}
	held, err := s.talk.TypeHere(r.Context(), id, personOf(r.Context()), text)
	if refusedSeat(w, r, err) {
		return
	}
	if err != nil {
		s.termError(w, r, id, err)
		return
	}
	sentQuietly(w, r, held)
}

// sentQuietly answers a line that the thread shows, with what it waits for when it is held: no toast for the message
// box, and a mark of a held line for the terminal.
func sentQuietly(w http.ResponseWriter, r *http.Request, held bool) {
	switch {
	case isHTMX(r):
		w.Header().Set("HX-Reswap", "none")
	case held:
		w.Header().Set(heldHeader, "1")
	}
	w.WriteHeader(http.StatusNoContent)
}

// typedText reads the line to type, and refuses one with nothing in it.
func typedText(w http.ResponseWriter, r *http.Request) (string, bool) {
	text, err := typedLine(w, r)
	if err == nil && strings.TrimSpace(text) != "" {
		return text, true
	}
	refuse(w, r, http.StatusBadRequest, msgTypeSomething)
	return "", false
}

// reopenedText is what a person is told once their line started task id again, which agent reads the conversation so far
// before it. The MCP reply passes no name, so it keeps saying "the agent".
func reopenedText(id domain.TaskID, agent string) string {
	return "Sent. Task #" + string(id) + " starts again; " + agentOr(agent, "the agent") + " reads the conversation so far, then your line."
}

// sentText is what a person is told once their line to task id went to agent, or is held for it. The MCP reply passes
// no name, so it keeps saying "the agent".
func sentText(held bool, state domain.State, id domain.TaskID, agent string) string {
	switch {
	case held:
		return agentOr(agent, "The agent") + " is not ready for input. Your line goes out once it is."
	case state == domain.Done:
		return "Sent. Task #" + string(id) + " runs again once " + agentOr(agent, "the agent") + " starts on it; a new publish makes the next version."
	}
	return "Sent to " + agentOr(agent, "the agent") + "."
}
