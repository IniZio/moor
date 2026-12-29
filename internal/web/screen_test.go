package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

type screenTasks struct {
	TaskReader
	t    domain.Task
	rows []domain.EventRow
}

func (s screenTasks) Load(context.Context, domain.TaskID) (domain.Task, error) { return s.t, nil }

func (s screenTasks) EventsAfter(_ context.Context, _ domain.TaskID, after int64, _ int) ([]domain.EventRow, error) {
	if after > 0 {
		return nil, nil
	}
	return s.rows, nil
}

func boxRows(t *testing.T, boxes ...domain.BoxData) []domain.EventRow {
	t.Helper()
	var rows []domain.EventRow
	for i, b := range boxes {
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, domain.EventRow{Seq: int64(i + 1), Kind: domain.KindBox, Data: data})
	}
	return rows
}

// echoScreens opens screens that send back what a viewer sends, after "echo:", or fails with err.
type echoScreens struct {
	mu  sync.Mutex
	all []*echoScreen
	err error
}

type echoScreen struct {
	box    domain.BoxName
	steer  bool
	out    chan []byte
	closed chan struct{}
	once   sync.Once
}

func (e *echoScreens) BoxScreen(_ context.Context, _ domain.TaskID, name domain.BoxName, steer bool) (io.ReadWriteCloser, error) {
	if e.err != nil {
		return nil, e.err
	}
	s := &echoScreen{box: name, steer: steer, out: make(chan []byte, 16), closed: make(chan struct{})}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, s)
	return s, nil
}

func (e *echoScreens) opened() []*echoScreen {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]*echoScreen(nil), e.all...)
}

func (s *echoScreen) Read(p []byte) (int, error) {
	select {
	case b := <-s.out:
		return copy(p, b), nil
	case <-s.closed:
		return 0, io.EOF
	}
}

func (s *echoScreen) Write(p []byte) (int, error) {
	select {
	case s.out <- append([]byte("echo:"), p...):
		return len(p), nil
	case <-s.closed:
		return 0, io.ErrClosedPipe
	}
}

func (s *echoScreen) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// screenRig is a portal for task 7, whose Box main runs, with a clock the test moves.
type screenRig struct {
	srv     *httptest.Server
	screens *echoScreens
	now     atomic.Pointer[time.Time]
}

func newScreenRig(t *testing.T, terms Terminals, rows []domain.EventRow) *screenRig {
	t.Helper()
	g := &screenRig{screens: &echoScreens{}}
	start := time.Now()
	g.now.Store(&start)
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret", ScreenKey: []byte("screen key")}, Deps{
		Terms: terms, Screens: g.screens, Tasks: screenTasks{t: domain.Task{ID: "7", State: domain.Running}, rows: rows},
		Now: func() time.Time { return *g.now.Load() },
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *screenRig) later(d time.Duration) {
	t := g.now.Load().Add(d)
	g.now.Store(&t)
}

// address asks the task page's question as person: a signed address of the screen of box.
func (g *screenRig) address(t *testing.T, task, box, person string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, g.srv.URL+"/api/tasks/"+task+"/box-screen/address?"+url.Values{"box": {box}}.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-User", person)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(got.Address, "/api/tasks/"+task+"/box-screen?") {
		t.Fatalf("the address answered %s %+v %v", resp.Status, got, err)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("the address may be kept: Cache-Control %q", cc)
	}
	return got.Address
}

// dialFrame dials address as the viewer's frame does: no session, and the Origin of a frame with no origin of its own.
func dialFrame(t *testing.T, base, address string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+address, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"null"}}})
	if err == nil {
		t.Cleanup(func() { _ = c.CloseNow() })
	}
	return c, resp, err //nolint:wrapcheck // the test reads the dial's own error
}

func readMsg(t *testing.T, c *websocket.Conn, want websocket.MessageType) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	if err != nil || typ != want {
		t.Fatalf("read %v %q %v, want a %v message", typ, b, err, want)
	}
	return b
}

func TestAScreenAddressOpensAWatchOnlyViewerOfItsBoxThatCarriesBytesBothWaysUntilTheSocketCloses(t *testing.T) {
	t.Parallel()
	g := newScreenRig(t, sessionless{}, boxRows(t, domain.BoxData{Name: "main"}, domain.BoxData{Name: "api"}))
	c, _, err := dialFrame(t, g.srv.URL, g.address(t, "7", "api", "Mia"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(readMsg(t, c, websocket.MessageText)); got != `{"ready":true}` {
		t.Fatalf("the screen opened with %s", got)
	}
	opened := g.screens.opened()
	if len(opened) != 1 || opened[0].box != "api" || opened[0].steer {
		t.Fatalf("the viewers opened %+v, want one watching Box api", opened)
	}
	if err := c.Write(context.Background(), websocket.MessageBinary, []byte("RFB 003.008\n")); err != nil {
		t.Fatal(err)
	}
	if got := string(readMsg(t, c, websocket.MessageBinary)); got != "echo:RFB 003.008\n" {
		t.Fatalf("the viewer read %q", got)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	select {
	case <-opened[0].closed:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the socket left the screen's stream open")
	}
}

func TestAScreenEndedInTheBoxClosesTheSocket(t *testing.T) {
	t.Parallel()
	g := newScreenRig(t, sessionless{}, boxRows(t, domain.BoxData{Name: "main"}))
	c, _, err := dialFrame(t, g.srv.URL, g.address(t, "7", "", "Mia"))
	if err != nil {
		t.Fatal(err)
	}
	readMsg(t, c, websocket.MessageText)
	_ = g.screens.opened()[0].Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("after the screen ended the socket read %v", err)
	}
}

func TestAScreenAddressThatIsMissingExpiredOrForAnotherTaskBoxPersonOrModeIsRefusedBeforeAnyViewerOpens(t *testing.T) {
	t.Parallel()
	g := newScreenRig(t, sessionless{}, boxRows(t, domain.BoxData{Name: "main"}, domain.BoxData{Name: "api"}))
	good := g.address(t, "7", "main", "Mia")
	path, query, _ := strings.Cut(good, "?")
	with := func(key, value string) string {
		q, _ := url.ParseQuery(query)
		q.Set(key, value)
		return path + "?" + q.Encode()
	}
	for name, address := range map[string]string{
		"no signature":   path + "?box=main&mode=watch&person=Mia",
		"another task":   strings.Replace(good, "/tasks/7/", "/tasks/8/", 1),
		"another Box":    with("box", "api"),
		"another person": with("person", "Ana"),
		"the steer mode": with("mode", "steer"),
		"a later expiry": with("exp", fmt.Sprint(g.now.Load().Add(time.Hour).Unix())),
		"a broken sig":   with("sig", "AAAA"),
	} {
		if _, resp, err := dialFrame(t, g.srv.URL, address); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: dialled %v %v, want 403", name, err, resp)
		}
	}
	g.later(61 * time.Second)
	if _, resp, err := dialFrame(t, g.srv.URL, good); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("an address 61 s old dialled %v %v, want 403", err, resp)
	}
	if n := len(g.screens.opened()); n != 0 {
		t.Errorf("the refused addresses opened %d viewers", n)
	}
}

func TestAPersonWhoMayNotSeeTheTaskGetsNoScreenAddress(t *testing.T) {
	t.Parallel()
	s := newServer(Config{ScreenKey: []byte("screen key")}, Deps{Screens: &echoScreens{}, Tasks: screenTasks{t: domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}}}})
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, domain.Person("ana"))
			sight := domain.SightOf(domain.Reach{FetchedAt: time.Now()}, "GitHub", time.Now())
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, sight)))
		})
	})
	s.taskRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tasks/7/box-screen/address", nil))
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "sig=") {
		t.Errorf("a person who may not see task 7 got %d %s", w.Code, w.Body)
	}
}

func firstScreenNotice(t *testing.T, rows []domain.EventRow, err error) string {
	t.Helper()
	g := newScreenRig(t, sessionless{}, rows)
	g.screens.err = err
	c, _, derr := dialFrame(t, g.srv.URL, g.address(t, "7", "main", "Mia"))
	if derr != nil {
		t.Fatal(derr)
	}
	return string(readMsg(t, c, websocket.MessageText))
}

func TestAScreenThatCannotOpenSaysWhyInThePortalsWords(t *testing.T) {
	t.Parallel()
	running := boxRows(t, domain.BoxData{Name: "main"})
	old := fmt.Errorf("screen: %w", fmt.Errorf("screen of 7 in Box main: its runner speaks protocol 30, before 31, which opens it: %w: %w", domain.ErrOldRunner, domain.ErrRefused))
	blank := fmt.Errorf("screen: box.screen of 7: %w", &wire.Error{Code: wire.CodeInternal, Msg: "runner: screen of Box main of 7: the Box has no screen: XOpenDisplay failed (:0)"})
	for name, c := range map[string]struct {
		rows []domain.EventRow
		err  error
		want string
	}{
		"an old runner": {running, old, `{"ended":"this task's runner is a release older and cannot show the screen"}`},
		"no display":    {running, blank, `{"ended":"the Box has no screen: XOpenDisplay failed (:0)"}`},
		"a closed Box":  {boxRows(t, domain.BoxData{Name: "main", State: domain.BoxStopped}), nil, `{"ended":"Box main closed"}`},
		"a moving link": {running, domain.ErrLinkMoving, `{"reconnecting":true}`},
	} {
		if got := firstScreenNotice(t, c.rows, c.err); got != c.want {
			t.Errorf("%s: the screen said %s, want %s", name, got, c.want)
		}
	}
}

type heldElsewhere struct {
	sessionless
	holder string
}

func (h heldElsewhere) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return h.holder, false, nil
}

func TestAScreenOnAnotherReplicaHopsToTheOneHoldingTheLink(t *testing.T) {
	t.Parallel()
	rows := boxRows(t, domain.BoxData{Name: "main"})
	holding := newScreenRig(t, sessionless{}, rows)
	g := newScreenRig(t, heldElsewhere{holder: holding.srv.URL}, rows)
	c, _, err := dialFrame(t, g.srv.URL, g.address(t, "7", "main", "Mia"))
	if err != nil {
		t.Fatal(err)
	}
	readMsg(t, c, websocket.MessageText)
	if err := c.Write(context.Background(), websocket.MessageBinary, []byte("hop")); err != nil {
		t.Fatal(err)
	}
	if got := string(readMsg(t, c, websocket.MessageBinary)); got != "echo:hop" || len(holding.screens.opened()) != 1 || len(g.screens.opened()) != 0 {
		t.Errorf("through the hop the viewer read %q", got)
	}
}

func TestTheScreenViewerPageIsSandboxedAndFramedByThePortalAlone(t *testing.T) {
	t.Parallel()
	g := newScreenRig(t, sessionless{}, nil)
	resp, err := http.Get(g.srv.URL + "/static/screen.html")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	const want = "default-src 'none'; script-src 'self'; connect-src 'self'; img-src data: blob:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
	if got := resp.Header.Get("Content-Security-Policy"); got != want {
		t.Errorf("Content-Security-Policy\n got %s\nwant %s", got, want)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(string(body), `<script type="module" src="/static/screen.js"></script>`) {
		t.Errorf("the viewer page: %v\n%s", resp.Header, body)
	}
	script, err := http.Get(g.srv.URL + "/static/screen.js")
	if err != nil {
		t.Fatal(err)
	}
	_ = script.Body.Close()
	if script.StatusCode != http.StatusOK || script.Header.Get("Access-Control-Allow-Origin") != "*" || !strings.HasPrefix(script.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("a frame with no origin cannot run the viewer's module: %s %v", script.Status, script.Header)
	}
}
