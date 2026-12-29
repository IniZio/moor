package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// BoxScreens opens a viewer on the display of one of a task's running Boxes on the replica that holds its link, raw RFB
// bytes both ways, its input passed on only when steer. Closing it ends the viewer in the Box.
type BoxScreens interface {
	BoxScreen(ctx context.Context, id domain.TaskID, name domain.BoxName, steer bool) (io.ReadWriteCloser, error)
}

// watchScreen is who may watch a task's screen: anyone who may see the task, as the Agent tab observes. The address and
// the tab both ask it, so a narrower rule here narrows both.
var watchScreen = seeTask

// screenWatch is the mode of every screen address until a person may take a screen over.
const screenWatch = "watch"

// screenLife is how long a screen address lets its viewer connect. The stream it opened lives on after.
const screenLife = 60 * time.Second

const (
	screenWatching  = "You are watching the agent's screen."
	screenOldRunner = "this task's runner is a release older and cannot show the screen"
)

// screenSentence is what the Screen tab says of b: that the person watches it while it runs, else what the Box tab
// says of it. any is false for a task that has no Box yet.
func screenSentence(b domain.NamedBox, any bool) string {
	if any && noShell(b) == "" {
		return screenWatching
	}
	return boxSentence(b, any)
}

// ScreenPath is the address of a task's Screen tab, which opens on its first Box. id is the task's id as an address
// writes it.
func ScreenPath(id string) string { return "/tasks/" + id + "/" + partScreen }

func screenHref(id string, name domain.BoxName) string {
	return ScreenPath(id) + "?" + url.Values{"box": {string(name)}}.Encode()
}

// screenPass is what a signed screen address names: the person it was given to, the task, its Box and the mode.
type screenPass struct {
	Person domain.Person
	Task   domain.TaskID
	Box    domain.BoxName
	Mode   string
}

// screenReady opens the stream: the binary messages after it are the Box's RFB bytes.
type screenReady struct {
	Ready bool `json:"ready"`
}

func (s *server) screenRoutes(r chi.Router) {
	if !s.servesScreens() {
		return
	}
	r.Get("/static/screen.html", s.screenViewer)
	r.Get("/static/screen.js", s.screenScript)
	r.Get("/api/tasks/{id}/box-screen", s.boxScreen)
	r.With(s.peer).Get("/internal/box-screen/{id}", s.localBoxScreen)
}

func (s *server) servesScreens() bool { return s.deps.Screens != nil && len(s.cfg.ScreenKey) > 0 }

func (s *server) screenSum(p screenPass, exp string) []byte {
	mac := hmac.New(sha256.New, s.cfg.ScreenKey)
	mac.Write([]byte("box screen\x00" + string(p.Person) + "\x00" + string(p.Task) + "\x00" + string(p.Box) + "\x00" + p.Mode + "\x00" + exp))
	return mac.Sum(nil)
}

// screenAddress is the path and query of the websocket that opens p's screen until expiry.
func (s *server) screenAddress(p screenPass, expiry time.Time) string {
	exp := strconv.FormatInt(expiry.Unix(), 10)
	q := url.Values{"person": {string(p.Person)}, "box": {string(p.Box)}, "mode": {p.Mode}, "exp": {exp}, "sig": {base64.RawURLEncoding.EncodeToString(s.screenSum(p, exp))}}
	return "/api/tasks/" + url.PathEscape(string(p.Task)) + "/box-screen?" + q.Encode()
}

// signedPass is the pass the request's address names, and whether its signature is of it and still lets it connect.
func (s *server) signedPass(r *http.Request) (screenPass, bool) {
	q := r.URL.Query()
	name, err := domain.ParseBoxName(q.Get("box"))
	p := screenPass{Person: domain.Person(q.Get("person")), Task: taskID(r), Box: name, Mode: q.Get("mode")}
	unix, errExp := strconv.ParseInt(q.Get("exp"), 10, 64)
	sig, errSig := base64.RawURLEncoding.DecodeString(q.Get("sig"))
	return p, err == nil && errExp == nil && errSig == nil && q.Get("box") == string(name) && p.Mode == screenWatch &&
		goodPerson(string(p.Person)) && s.now().Before(time.Unix(unix, 0)) && hmac.Equal(sig, s.screenSum(p, q.Get("exp")))
}

// screenAddressFor serves POST /api/tasks/{id}/box-screen/address?box= to a person who may watch the task: an address
// of the screen of the Box named, main when none, which the tab's viewer connects with once.
func (s *server) screenAddressFor(w http.ResponseWriter, r *http.Request) {
	name, err := domain.ParseBoxName(r.URL.Query().Get("box"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	p := screenPass{Person: personOf(r.Context()), Task: taskID(r), Box: name, Mode: screenWatch}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"address": s.screenAddress(p, s.now().Add(screenLife))})
}

// screenViewerPolicy sandboxes the viewer even outside the tab's frame, to the portal's own scripts, socket and pages.
const screenViewerPolicy = "default-src 'none'; script-src 'self'; connect-src 'self'; img-src data: blob:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"

// screenViewer serves the page the Screen tab frames.
func (s *server) screenViewer(w http.ResponseWriter, _ *http.Request) {
	page, err := staticFiles.ReadFile("static/screen.html")
	if err != nil {
		http.Error(w, msgServerError, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", screenViewerPolicy)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(page)
}

// screenScript serves the viewer's public module script, which a frame with no origin loads only with CORS.
func (s *server) screenScript(w http.ResponseWriter, _ *http.Request) {
	script, err := staticFiles.ReadFile("static/screen.js")
	if err != nil {
		http.Error(w, msgServerError, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	_, _ = w.Write(script)
}

// boxScreen serves GET /api/tasks/{id}/box-screen to the holder of a live signed address: a websocket on a viewer of the
// display of the Box the address names, a text message first, then the Box's RFB bytes as binary messages both ways.
// The viewer's frame has no origin and no session, so the signature is what this trusts, not the Origin or a cookie. When
// another replica holds the link, the connection hops there as the person the address names.
func (s *server) boxScreen(w http.ResponseWriter, r *http.Request) {
	p, ok := s.signedPass(r)
	if !ok {
		http.Error(w, "this screen address is not valid now: open the Screen tab again", http.StatusForbidden)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), personKey{}, p.Person))
	holder, here, err := s.deps.Terms.TermHolder(r.Context(), p.Task)
	if err == nil {
		err = s.runsBox(r.Context(), p.Task, string(p.Box))
	}
	if err == nil && !here {
		err = s.hop(w, r, holder, "/internal/box-screen/"+string(p.Task))
	}
	if err != nil || here {
		s.screen(w, r, p, err)
	}
}

func (s *server) localBoxScreen(w http.ResponseWriter, r *http.Request) {
	id := taskID(r)
	_, here, err := s.deps.Terms.TermHolder(r.Context(), id)
	if err == nil && !here {
		err = errMovedOff
	}
	name, nameErr := domain.ParseBoxName(r.URL.Query().Get("box"))
	if err == nil && nameErr != nil {
		err = &wire.Error{Code: wire.CodeRefused, Msg: nameErr.Error()}
	}
	s.screen(w, r, screenPass{Person: personOf(r.Context()), Task: id, Box: name, Mode: screenWatch}, err)
}

// screen serves one viewer on the replica that holds the link and carries bytes both ways until either end goes.
func (s *server) screen(w http.ResponseWriter, r *http.Request, p screenPass, routeErr error) {
	rc := http.NewResponseController(w)
	_, _ = rc.SetReadDeadline(noDeadline), rc.SetWriteDeadline(noDeadline)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(maxMessage)
	var st io.ReadWriteCloser
	if routeErr == nil {
		st, routeErr = s.deps.Screens.BoxScreen(r.Context(), p.Task, p.Box, false)
	}
	if routeErr != nil {
		state, ok := s.stateOf(r.Context(), p.Task)
		_ = writeText(r.Context(), c, screenNotice(state, ok, routeErr))
		_ = c.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if writeText(ctx, c, screenReady{Ready: true}) != nil {
		return
	}
	go func() {
		defer cancel()
		if screenOut(ctx, c, st) {
			_ = c.Close(websocket.StatusNormalClosure, "")
		}
	}()
	go ping(ctx, c)
	screenIn(ctx, c, st)
}

// screenOut sends the Box's bytes to the browser until either end goes. It says whether the screen ended in the Box.
func screenOut(ctx context.Context, c *websocket.Conn, st io.Reader) bool {
	buf := make([]byte, 64<<10)
	for {
		n, err := st.Read(buf)
		if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
			return false
		}
		if err != nil {
			return true
		}
	}
}

// screenIn passes the viewer's RFB messages to the Box until either end goes.
func screenIn(ctx context.Context, c *websocket.Conn, st io.Writer) {
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageBinary {
			continue
		}
		if _, err := st.Write(b); err != nil {
			return
		}
	}
}

// screenNotice is why the screen opens no viewer: the words of a runner too old or a Box with no display, else what
// the Box strip says for the same state.
func screenNotice(st domain.State, ok bool, err error) any {
	var we *wire.Error
	switch {
	case errors.Is(err, domain.ErrOldRunner):
		return termEnded{Ended: screenOldRunner}
	case errors.As(err, &we) && strings.Contains(we.Msg, domain.ErrNoScreen.Error()):
		return termEnded{Ended: we.Msg[strings.Index(we.Msg, domain.ErrNoScreen.Error()):]}
	}
	return shellNotice(st, ok, err)
}
