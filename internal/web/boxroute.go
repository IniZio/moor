package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Boxes starts, stops and lists a task's Boxes for its desk. VerifyTask tells whether token is the task's own
// task-scope token. EnsureBox blocks until the start ends; it and StopBox run only on the replica that holds the
// task's link. BoxesOf reads the rows, so any replica answers it.
type Boxes interface {
	VerifyTask(id domain.TaskID, token string) bool
	EnsureBox(ctx context.Context, id domain.TaskID, name domain.BoxName, fresh bool, reason string) (wire.BoxAnswer, error)
	StopBox(ctx context.Context, id domain.TaskID, name domain.BoxName) error
	BoxesOf(ctx context.Context, id domain.TaskID) ([]domain.NamedBox, error)
	BoxExec(ctx context.Context, id domain.TaskID, name domain.BoxName, start domain.ExecStart) (wire.BoxExecStarted, error)
	BoxExecWait(ctx context.Context, id domain.TaskID, name domain.BoxName, n, seconds int) (wire.BoxExecResult, error)
	BoxExecKill(ctx context.Context, id domain.TaskID, name domain.BoxName, n int) (wire.BoxExecResult, error)
}

type listedBox struct {
	Name   string          `json:"name"`
	State  domain.BoxState `json:"state"`
	Detail string          `json:"detail,omitempty"`
}

// boxRoutes serve the desk's Boxes with its task's token and no person, and the hops of them between replicas. The
// route of one unnamed Box is main's, as the desk asked before Boxes had names.
func (s *server) boxRoutes(r chi.Router) {
	if s.deps.Boxes == nil {
		return
	}
	r.Post("/internal/tasks/{id}/box", s.deskBox(s.startHere))
	r.Post("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.startHere))
	r.Get("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.execHere))
	r.Delete("/internal/tasks/{id}/boxes/{name}", s.deskBox(s.stopHere))
	r.Get("/internal/tasks/{id}/boxes", s.listBoxes)
	r.With(s.replica).Post("/internal/box/{id}", s.local(s.startHere))
	r.With(s.replica).Post("/internal/box/{id}/{name}", s.local(s.startHere))
	r.With(s.replica).Get("/internal/box/{id}/{name}", s.local(s.execHere))
	r.With(s.replica).Delete("/internal/box/{id}/{name}", s.local(s.stopHere))
	r.With(s.replica).Post("/internal/box/{id}/{name}/exec", s.local(s.execOpHere))
}

func (s *server) deskBox(here func(http.ResponseWriter, *http.Request, domain.TaskID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := taskID(r)
		if !s.deps.Boxes.VerifyTask(id, bearer(r)) {
			http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
			return
		}
		name, ok := boxName(w, r)
		if !ok {
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": faultWords(r.Context(), err, "moor could not read the ask", "box ask not read", "task", id)})
			return
		}
		// A replica that begins to stop ends the ask, as it ends the Box waits of its MCP tools, so it answers while its
		// connection still stands.
		waited, stop := s.untilStopping(r.Context())
		defer stop()
		s.awaitLink(w, r.WithContext(waited), id, boxAsk{body: body, path: "/internal/box/" + string(id) + "/" + string(name), here: here})
	}
}

// awaitLink runs the ask where the link of id is, looking again while its host restarts, and then gives the last answer
// it met. A once ask is not sent again after it may have run.
func (s *server) awaitLink(w http.ResponseWriter, r *http.Request, id domain.TaskID, a boxAsk) {
	liftDeadlines(w)
	again := func(err error) bool {
		return (!a.once || !errors.Is(err, errAnswerLost)) && s.relinking(r.Context(), id, err)
	}
	err := s.whileRelinking(r.Context(), again, func() error {
		r.Body = io.NopCloser(bytes.NewReader(a.body))
		return s.toLink(w, r, id, a.path, a.here)
	})
	if err != nil {
		s.lastAnswer(w, r.WithContext(context.WithoutCancel(r.Context())), id, err)
	}
}

// whileRelinking runs look, and runs it again while again says its error is a host that restarts. It gives look's last
// error once the host stays away for the bound, ctx ends or this replica begins to stop.
func (s *server) whileRelinking(ctx context.Context, again func(error) bool, look func() error) error {
	var bound <-chan time.Time
	for {
		err := look()
		if err == nil || !again(err) {
			return err
		}
		if bound == nil {
			// From the first miss, since a look may itself be a long wait that the restart cut.
			bound = time.After(cmp.Or(s.cfg.RelinkWait, relinkWait))
		}
		select {
		case <-bound:
		case <-ctx.Done():
		case <-s.cfg.Stopping:
		case <-time.After(relinkPoll):
			continue
		}
		return err
	}
}

func liftDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
}

// relinkWait stays under the 60 seconds after which MCP clients and HTTP gateways commonly give up on a silent call.
const relinkWait = 55 * time.Second

// relinkPoll is how often a Box ask looks again for the runner's link while the runner redials.
const relinkPoll = 250 * time.Millisecond

// toLink runs the ask here when this replica holds the task's link and hops it to the holder otherwise. It answers
// nothing when the link is not where it looked, or when the ask met the link moving, so the ask can look again: an
// answer marked relink is held back here as a hop holds back the holder's.
func (s *server) toLink(w http.ResponseWriter, r *http.Request, id domain.TaskID, path string, here func(http.ResponseWriter, *http.Request, domain.TaskID)) error {
	holder, isHere, err := s.deps.Terms.TermHolder(r.Context(), id)
	switch {
	case err != nil:
		return fmt.Errorf("the link of %s: %w", id, err)
	case isHere:
		rw := &relinkWriter{w: w, header: http.Header{}}
		here(rw, r, id)
		if rw.held != nil {
			return rw.held
		}
		return nil
	default:
		return s.hop(w, r, holder, path)
	}
}

// lastAnswer answers an ask that looks no more: an answer held back as it is, any other failure as boxError words it.
func (s *server) lastAnswer(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	var held *heldAnswer
	if !errors.As(err, &held) {
		s.boxError(w, r, id, err)
		return
	}
	maps.Copy(w.Header(), held.header)
	w.WriteHeader(held.code)
	_, _ = w.Write(held.body.Bytes())
}

// heldAnswer is an answer to an ask run here that its handler marked relink: the task's link is moving.
type heldAnswer struct {
	code   int
	header http.Header
	body   bytes.Buffer
}

func (a *heldAnswer) Error() string { return "the task's link moved while the ask ran" }
func (a *heldAnswer) Unwrap() error { return domain.ErrLinkMoving }

// relinkWriter passes an answer through to w unless its handler marks it relink, which it holds back instead.
type relinkWriter struct {
	w      http.ResponseWriter
	header http.Header
	held   *heldAnswer
	sent   bool
}

func (rw *relinkWriter) Header() http.Header { return rw.header }

// Unwrap lets http.NewResponseController reach w, as startHere lifts its deadlines through it.
func (rw *relinkWriter) Unwrap() http.ResponseWriter { return rw.w }

func (rw *relinkWriter) WriteHeader(code int) {
	switch {
	case rw.sent || rw.held != nil:
	case rw.header.Get(relinkHeader) != "":
		rw.held = &heldAnswer{code: code, header: rw.header}
	default:
		maps.Copy(rw.w.Header(), rw.header)
		rw.w.WriteHeader(code)
		rw.sent = true
	}
}

func (rw *relinkWriter) Write(p []byte) (int, error) {
	rw.WriteHeader(http.StatusOK)
	if rw.held != nil {
		return rw.held.body.Write(p) //nolint:wrapcheck // a bytes.Buffer never fails
	}
	n, err := rw.w.Write(p)
	if err != nil {
		return n, fmt.Errorf("write the answer: %w", err)
	}
	return n, nil
}

// relinking tells whether err is the link of a running task or a held Box gone missing while its host restarts. A host not
// heard for long, or revoked, is not waited for.
func (s *server) relinking(ctx context.Context, id domain.TaskID, err error) bool {
	if !errors.Is(err, domain.ErrNoSession) || errors.Is(err, domain.ErrRefused) {
		return false
	}
	if domain.IsHeldBox(id) {
		b, ok := s.heldBox(ctx, id)
		m, known := s.hostOf(ctx, b.Host)
		return ok && known && errors.Is(err, domain.ErrLinkMoving) && m.Relinks(s.now())
	}
	t, loadErr := s.deps.Tasks.Load(ctx, id)
	if loadErr != nil || !t.State.HasSession() {
		return false
	}
	m, known := s.hostOf(ctx, t.Runner)
	return !known || m.Relinks(s.now())
}

func (s *server) hostOf(ctx context.Context, id domain.RunnerID) (domain.Machine, bool) {
	if s.deps.Machines == nil {
		return domain.Machine{}, false
	}
	ms, err := s.deps.Machines.Machines(ctx)
	i := slices.IndexFunc(ms, func(m domain.Machine) bool { return m.ID == id })
	if err != nil || i < 0 {
		return domain.Machine{}, false
	}
	return ms[i], true
}

// boxName reads the Box a route names, main when it names none, and answers a bad name itself.
func boxName(w http.ResponseWriter, r *http.Request) (domain.BoxName, bool) {
	name, err := domain.ParseBoxName(chi.URLParam(r, "name"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return "", false
	}
	return name, true
}

// startHere waits for the start as long as it takes: the desk's command bounds the wait, not the server's timeouts.
func (s *server) startHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	fresh, _ := strconv.ParseBool(r.URL.Query().Get("fresh"))
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var in struct{ Reason string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
	out, err := s.deps.Boxes.EnsureBox(r.Context(), id, name, fresh, commandLine(in.Reason))
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// commandLine is a command as the pages show it, on one line of at most 120 characters.
func commandLine(s string) string {
	r := []rune(strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)), " "))
	return string(r[:min(len(r), 120)])
}

// execHere is box exec's ask: a Box the task made is started when stopped, and a name it never made starts nothing.
func (s *server) execHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	boxes, err := s.deps.Boxes.BoxesOf(r.Context(), id)
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	if name != domain.MainBox && !slices.ContainsFunc(boxes, func(b domain.NamedBox) bool { return b.Name == name }) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this task has no Box " + string(name)})
		return
	}
	r.URL.RawQuery = ""
	s.startHere(w, r, id)
}

// execAsk is an exec tool's ask of the replica that holds the task's link. Op is start, wait, kill or
// repeat, a start that may have been asked already: a replica that knows no tokens refuses it rather than start it twice.
type execAsk struct {
	Op      string `json:"op"`
	Command string `json:"command,omitempty"`
	Token   string `json:"token,omitempty"`
	N       int    `json:"n,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
}

const maxExecAsk = 1 << 20

// execOpHere runs an exec tool's ask. A wait runs as long as the tool bounds it, past the server's timeouts.
func (s *server) execOpHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	var a execAsk
	if err := json.NewDecoder(io.LimitReader(r.Body, maxExecAsk)).Decode(&a); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": faultWords(r.Context(), err, "moor could not read the exec ask", "exec ask not read", "task", id)})
		return
	}
	var out any
	var err error
	switch a.Op {
	case "start", "repeat":
		out, err = s.startExec(r.Context(), id, name, domain.ExecStart{Command: a.Command, Token: a.Token, Repeat: a.Op == "repeat"})
	case "wait":
		out, err = s.deps.Boxes.BoxExecWait(r.Context(), id, name, a.N, a.Seconds)
	case "kill":
		out, err = s.deps.Boxes.BoxExecKill(r.Context(), id, name, a.N)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no exec op " + a.Op})
		return
	}
	var refused *wire.Error
	var woke domain.BoxRefusal
	switch {
	case errors.As(err, &woke):
		writeJSON(w, http.StatusConflict, map[string]string{"error": string(woke)})
	case errors.Is(err, domain.ErrOldRunner):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this task's runner is too old for exec; the box command still works for it"})
	case errors.As(err, &refused) && refused.Code == wire.CodeRefused:
		writeJSON(w, http.StatusConflict, map[string]string{"error": refused.Msg})
	case errors.Is(err, domain.ErrNoExecToken):
		msg := strings.TrimSuffix(faultWords(r.Context(), err, "The Box did not answer.", "box did not answer", "task", id), "\n")
		writeJSON(w, http.StatusConflict, map[string]string{"error": msg + "\n" + maybeStarted})
	case err != nil && a.Op != "start":
		w.Header().Set(relinkHeader, "1")
		s.boxError(w, r, id, err)
	case err != nil:
		s.boxError(w, r, id, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// maybeStarted ends the answer to a start that was cut, when nothing can tell whether its command started.
const maybeStarted = "the command may have started, and no exec id came back\n"

// startExec starts a command in the Box. A held Box is woken first, here where its host's link is, as an ssh into it is.
func (s *server) startExec(ctx context.Context, id domain.TaskID, name domain.BoxName, start domain.ExecStart) (wire.BoxExecStarted, error) {
	if domain.IsHeldBox(id) && s.deps.HeldBoxes != nil {
		if err := s.deps.HeldBoxes.WakeBox(ctx, id); err != nil {
			return wire.BoxExecStarted{}, fmt.Errorf("wake Box %s: %w", id, err)
		}
	}
	return s.deps.Boxes.BoxExec(ctx, id, name, start) //nolint:wrapcheck // execOpHere answers its error as it did before the wake
}

func (s *server) stopHere(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	name, ok := boxName(w, r)
	if !ok {
		return
	}
	if err := s.deps.Boxes.StopBox(r.Context(), id, name); err != nil {
		s.boxError(w, r, id, err)
		return
	}
	writeJSON(w, http.StatusOK, listedBox{Name: string(name), State: domain.BoxStopped})
}

func (s *server) listBoxes(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	if !s.deps.Boxes.VerifyTask(id, bearer(r)) {
		http.Error(w, "this route takes the task's own token", http.StatusUnauthorized)
		return
	}
	boxes, err := s.deps.Boxes.BoxesOf(r.Context(), id)
	if err != nil {
		s.boxError(w, r, id, err)
		return
	}
	out := make([]listedBox, len(boxes))
	for i, b := range boxes {
		out[i] = listedBox{Name: string(b.Name), State: b.State, Detail: b.Detail}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string][]listedBox{"boxes": out})
}

// boxError answers a Box ask that did not come to an outcome. A name the task has no Box by is the asker's to fix. One
// cut short, whose start may carry on, is worth asking again, which 503 says; a task with no session is not, nor one
// the runner refused, which says why in its own words. Any other fault goes to the log alone.
func (s *server) boxError(w http.ResponseWriter, r *http.Request, id domain.TaskID, err error) {
	var refused *wire.Error
	switch {
	case errors.Is(err, domain.ErrBadBoxName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, domain.ErrSlotGivenUp):
		writeJSON(w, http.StatusConflict, map[string]string{"error": slotGivenUp})
	case errors.Is(err, domain.ErrParkedUntilReply):
		writeJSON(w, http.StatusConflict, map[string]string{"error": strings.TrimPrefix(domain.ErrParkedUntilReply.Error(), domain.ErrRefused.Error()+": ")})
	case !errors.Is(err, errAnswerLost) && (errors.Is(err, domain.ErrNoSession) || errors.Is(err, domain.ErrNotFound)):
		if status, msg := s.termProblem(r.Context(), id, err); msg == conversation.RunnerReconnecting || status == http.StatusServiceUnavailable {
			w.Header().Set(relinkHeader, "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": msg + askAgain})
			return
		}
		s.termError(w, r, id, err)
	case errors.As(err, &refused) && refused.Code == wire.CodeRefused:
		writeJSON(w, http.StatusConflict, map[string]string{"error": refused.Msg})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": faultWords(r.Context(), err, "The Box did not answer.", "box did not answer", "task", id) + askAgain})
	}
}

// askAgain ends the answer to an ask the Box route cut short, for the box command's user.
const askAgain = " Run the command again."

// replica admits a hop that carries the secret the portal replicas share and names no person.
func (s *server) replica(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.cfg.InternalSecret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.InternalSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "not a portal replica", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
