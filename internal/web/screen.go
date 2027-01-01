package web

import (
	"cmp"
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

// screenMode is what a screen address lets its viewer do: watch the display, or steer it while holding the task's
// screen seat. Who may steer is who may steer the task, asked when the address is made.
type screenMode string

const (
	screenWatch screenMode = "watch"
	screenSteer screenMode = "steer"
)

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

func screenHref(id string, name domain.BoxName) string {
	return domain.ScreenPath(id) + "?" + url.Values{"box": {string(name)}}.Encode()
}

// screenPass is what a signed screen address names: the person it was given to, the task, its Box and the mode.
type screenPass struct {
	Person domain.Person
	Task   domain.TaskID
	Box    domain.BoxName
	Mode   screenMode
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
	mac.Write([]byte("box screen\x00" + string(p.Person) + "\x00" + string(p.Task) + "\x00" + string(p.Box) + "\x00" + string(p.Mode) + "\x00" + exp))
	return mac.Sum(nil)
}

// screenAddress is the path and query of the websocket that opens p's screen until expiry.
func (s *server) screenAddress(p screenPass, expiry time.Time) string {
	exp := strconv.FormatInt(expiry.Unix(), 10)
	q := url.Values{"person": {string(p.Person)}, "box": {string(p.Box)}, "mode": {string(p.Mode)}, "exp": {exp}, "sig": {base64.RawURLEncoding.EncodeToString(s.screenSum(p, exp))}}
	return "/api/tasks/" + url.PathEscape(string(p.Task)) + "/box-screen?" + q.Encode()
}

// signedPass is the pass the request's address names, and whether its signature is of it and still lets it connect.
func (s *server) signedPass(r *http.Request) (screenPass, bool) {
	q := r.URL.Query()
	name, err := domain.ParseBoxName(q.Get("box"))
	p := screenPass{Person: domain.Person(q.Get("person")), Task: taskID(r), Box: name, Mode: screenMode(q.Get("mode"))}
	unix, errExp := strconv.ParseInt(q.Get("exp"), 10, 64)
	sig, errSig := base64.RawURLEncoding.DecodeString(q.Get("sig"))
	return p, err == nil && errExp == nil && errSig == nil && q.Get("box") == string(name) && (p.Mode == screenWatch || p.Mode == screenSteer) &&
		goodPerson(string(p.Person)) && s.now().Before(time.Unix(unix, 0)) && hmac.Equal(sig, s.screenSum(p, q.Get("exp")))
}

// screenAddressReply is a signed address and whether it steers, so the viewer passes the person's input on.
type screenAddressReply struct {
	Address string `json:"address"`
	Steer   bool   `json:"steer,omitempty"`
}

// screenAddressFor serves POST /api/tasks/{id}/box-screen/address?box=&mode= to a person who may watch the task: an
// address of the screen of the Box named, main when none, which the tab's viewer connects with once. Mode steer, which
// takes the screen over, is made only for a person who may steer the task.
func (s *server) screenAddressFor(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name, err := domain.ParseBoxName(q.Get("box"))
	mode := screenMode(cmp.Or(q.Get("mode"), string(screenWatch)))
	if err == nil && mode != screenWatch && mode != screenSteer {
		err = errors.New("mode is watch or steer")
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if why := sightOf(r.Context()).Refusal(taskOf(r.Context()).Repo); mode == screenSteer && why != "" {
		refusal(w, r, http.StatusForbidden, why)
		return
	}
	p := screenPass{Person: personOf(r.Context()), Task: taskID(r), Box: name, Mode: mode}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, screenAddressReply{Address: s.screenAddress(p, s.now().Add(screenLife)), Steer: mode == screenSteer})
}

// heldScreenAddress serves POST /api/boxes/{ref}/screen/address?mode= to whoever sees the held Box ref names: an
// address of its screen, which the Box page's viewer connects with once. Mode steer, which takes the screen over, is
// made for the Box's maker alone.
func (s *server) heldScreenAddress(w http.ResponseWriter, r *http.Request) {
	mode := screenMode(cmp.Or(r.URL.Query().Get("mode"), string(screenWatch)))
	if mode != screenWatch && mode != screenSteer {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode is watch or steer"})
		return
	}
	b, ok := s.heldScreenAsk(w, r, mode)
	if !ok {
		return
	}
	p := screenPass{Person: personOf(r.Context()), Task: b.Key, Box: domain.MainBox, Mode: mode}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, screenAddressReply{Address: s.screenAddress(p, s.now().Add(screenLife)), Steer: mode == screenSteer})
}

// heldScreenHand serves POST /api/boxes/{ref}/screen/hand?saw=take|back to the held Box's maker, as a task's strip
// asks it: whether to act, by who holds the Box's screen seat.
func (s *server) heldScreenHand(w http.ResponseWriter, r *http.Request) {
	saw := r.URL.Query().Get("saw")
	if saw != "take" && saw != "back" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "saw is take or back"})
		return
	}
	b, ok := s.heldScreenAsk(w, r, screenSteer)
	if !ok {
		return
	}
	holder := s.hereOf(r.Context(), b.Key).Screen.Person
	writeJSON(w, http.StatusOK, map[string]bool{"act": (holder == personOf(r.Context())) == (saw == "back")})
}

// heldScreenAsk is the held Box a screen ask of mode names, refusing a Box the person does not see and steer to anyone
// but the Box's maker.
func (s *server) heldScreenAsk(w http.ResponseWriter, r *http.Request, mode screenMode) (domain.Box, bool) {
	b, err := s.seenHeld(r.Context(), chi.URLParam(r, "ref"))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	case mode == screenSteer && b.Allows(personOf(r.Context()), domain.ActEnter) != nil:
		refusal(w, r, http.StatusForbidden, msgNotMaker)
	default:
		return b, true
	}
	return domain.Box{}, false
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
	mode := screenWatch
	if r.URL.Query().Get("mode") == string(screenSteer) {
		mode = screenSteer
	}
	s.screen(w, r, screenPass{Person: personOf(r.Context()), Task: id, Box: name, Mode: mode}, err)
}

// screen serves one viewer on the replica that holds the link and carries bytes both ways until either end goes. A
// steering viewer holds the task's screen seat while it lasts, and is closed once another person takes it.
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
		st, routeErr = s.deps.Screens.BoxScreen(r.Context(), p.Task, p.Box, p.Mode == screenSteer)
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
	var dropped <-chan struct{}
	if p.Mode == screenSteer {
		seat := s.takeScreen(ctx, p)
		defer s.handBack(ctx, p, seat)
		dropped = seat.v.Dropped
		go func() {
			select {
			case <-dropped:
				_ = c.Close(closeSeatTaken, "another person took over the screen")
			case <-ctx.Done():
			}
		}()
	}
	screenIn(ctx, c, st, dropped)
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

// screenIn passes the viewer's RFB messages to the Box until either end goes, and none once dropped closes: a steering
// viewer whose seat another person took passes nothing more on.
func screenIn(ctx context.Context, c *websocket.Conn, st io.Writer, dropped <-chan struct{}) {
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		select {
		case <-dropped:
			return
		default:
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
