package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// typedTerms keeps every line typed into the task's session.
type typedTerms struct {
	sessionless
	mu    sync.Mutex
	lines []string
}

func (k *typedTerms) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.lines = append(k.lines, text)
	return "", nil
}

func (k *typedTerms) typed() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.lines)
}

// screenRows keeps every change of hands on the screen as "kind by box".
type screenRows struct {
	mu   sync.Mutex
	rows []string
}

func (l *screenRows) RecordScreen(_ context.Context, _ domain.TaskID, kind domain.EventKind, d domain.ScreenData) (task.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, fmt.Sprintf("%s %s %s", kind, d.By, d.Box))
	return task.Outcome{}, nil
}

func (l *screenRows) kept() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.rows)
}

type seatRig struct {
	*screenRig
	terms *typedTerms
	log   *screenRows
}

func newSeatRig(t *testing.T) seatRig {
	t.Helper()
	g := seatRig{screenRig: &screenRig{screens: &echoScreens{}}, terms: &typedTerms{}, log: &screenRows{}}
	start := time.Now()
	g.now.Store(&start)
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Terms: g.terms, Screens: g.screens, ScreenLog: g.log,
		Tasks: screenTasks{t: domain.Task{ID: "7", State: domain.Running}, rows: boxRows(t, domain.BoxData{Name: "main"}, domain.BoxData{Name: "api"})},
		Now:   func() time.Time { return *g.now.Load() },
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g
}

// steerAddress asks for an address that takes over the screen of box, as the strip's Take over does for person.
func (g *screenRig) steerAddress(t *testing.T, task, box, person string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, g.srv.URL+"/api/tasks/"+task+"/box-screen/address?"+url.Values{"box": {box}, "mode": {"steer"}}.Encode(), nil)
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
		Steer   bool   `json:"steer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK || !got.Steer || !strings.Contains(got.Address, "mode=steer") {
		t.Fatalf("the steer address answered %s %+v %v", resp.Status, got, err)
	}
	return got.Address
}

// take opens a steering viewer as person and waits for its seat, which the line typed to the agent tells.
func (g seatRig) take(t *testing.T, person string, lines int) *websocket.Conn {
	t.Helper()
	c, _, err := dialFrame(t, g.srv.URL, g.steerAddress(t, "7", "main", person))
	if err != nil {
		t.Fatal(err)
	}
	readMsg(t, c, websocket.MessageText)
	g.typedSoon(t, lines)
	return c
}

func (g seatRig) typedSoon(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(g.terms.typed()) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("lines typed %q, want %d", g.terms.typed(), n)
		}
	}
}

func steerRouter(s *server, push bool) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, domain.Person("ana"))
			reach := domain.Reach{FetchedAt: time.Now(), Repos: []domain.RepoAccess{{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Push: push}}}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, domain.SightOf(reach, "GitHub", time.Now()))))
		})
	})
	s.taskRoutes(r)
	return r
}

// Taking the screen over is for who may steer the task, asked when the address is made: one who may see the task but
// not push to its repository watches only.
func TestASteerAddressIsMadeOnlyForAPersonWhoMaySteerTheTask(t *testing.T) {
	t.Parallel()
	s := newServer(Config{ScreenKey: []byte("screen key")}, Deps{Screens: &echoScreens{}, Tasks: screenTasks{t: domain.Task{ID: "7", Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}}}})
	ask := func(push bool, mode string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		steerRouter(s, push).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/tasks/7/box-screen/address?box=main&mode="+mode, nil))
		return w
	}
	if w := ask(false, "steer"); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "sig=") || !strings.Contains(w.Body.String(), "not push to it") {
		t.Errorf("one who may only see the task got %d %s", w.Code, w.Body)
	}
	if w := ask(false, "watch"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "mode=watch") {
		t.Errorf("one who may only see the task cannot watch: %d %s", w.Code, w.Body)
	}
	if w := ask(true, "steer"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "mode=steer") || !strings.Contains(w.Body.String(), `"steer":true`) {
		t.Errorf("one who may steer the task got %d %s", w.Code, w.Body)
	}
	if w := ask(true, "own"); w.Code != http.StatusBadRequest {
		t.Errorf("a mode of no kind got %d %s", w.Code, w.Body)
	}
}

func TestASteerAddressOpensASteeringViewerOfItsBoxAloneAndOnlyUntilItExpires(t *testing.T) {
	t.Parallel()
	g := newSeatRig(t)
	good := g.steerAddress(t, "7", "main", "Mia")
	path, query, _ := strings.Cut(good, "?")
	with := func(key, value string) string {
		q, _ := url.ParseQuery(query)
		q.Set(key, value)
		return path + "?" + q.Encode()
	}
	for name, address := range map[string]string{
		"another task":     strings.Replace(good, "/tasks/7/", "/tasks/8/", 1),
		"another Box":      with("box", "api"),
		"the watch mode":   with("mode", "watch"),
		"another person":   with("person", "Ana"),
		"its expiry moved": with("exp", fmt.Sprint(g.now.Load().Add(time.Hour).Unix())),
	} {
		if _, resp, err := dialFrame(t, g.srv.URL, address); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: dialled %v %v, want 403", name, err, resp)
		}
	}
	later := g.steerAddress(t, "7", "main", "Mia")
	c, _, err := dialFrame(t, g.srv.URL, good)
	if err != nil {
		t.Fatal(err)
	}
	readMsg(t, c, websocket.MessageText)
	if opened := g.screens.opened(); len(opened) != 1 || opened[0].box != "main" || !opened[0].steer {
		t.Fatalf("the viewers opened %+v, want one steering Box main", opened)
	}
	g.later(61 * time.Second)
	if _, resp, err := dialFrame(t, g.srv.URL, later); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("a steer address 61 s old dialled %v %v, want 403", err, resp)
	}
}

// One person holds a task's screen at a time: a second taker drops the first, whose socket closes for the page to watch
// again, and the agent is told each change of hands in moor's words, which the task keeps as rows.
func TestASecondTakerDropsTheFirstToWatchAndTheAgentIsToldEachChangeOfHands(t *testing.T) {
	t.Parallel()
	g := newSeatRig(t)
	mia := g.take(t, "Mia", 1)
	g.take(t, "Ana", 2)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := mia.Read(ctx); websocket.CloseStatus(err) != closeSeatTaken {
		t.Errorf("the first holder's socket read %v, want close %d", err, closeSeatTaken)
	}
	select {
	case <-g.screens.opened()[0].closed:
	case <-time.After(5 * time.Second):
		t.Error("the first holder's steering stream stayed open")
	}
	want := []string{domain.ScreenLine(domain.KindScreenTaken, "Mia", "main"), domain.ScreenLine(domain.KindScreenTaken, "Ana", "main")}
	if got := g.terms.typed(); !slices.Equal(got, want) {
		t.Errorf("typed to the agent %q, want %q", got, want)
	}
	if got, want := g.log.kept(), []string{"screen.taken Mia main", "screen.taken Ana main"}; !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
}

// Hand back closes the steering socket; a page closed or a tab hidden drops it without a close message. Either hands
// the screen back, and the agent is told.
func TestHandingBackOrClosingThePageHandsTheScreenBack(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(*websocket.Conn){
		"hand back":   func(c *websocket.Conn) { _ = c.Close(websocket.StatusNormalClosure, "") },
		"page closed": func(c *websocket.Conn) { _ = c.CloseNow() },
	} {
		g := newSeatRig(t)
		leave(g.take(t, "Mia", 1))
		g.typedSoon(t, 2)
		if got, want := g.terms.typed()[1], domain.ScreenLine(domain.KindScreenReturned, "Mia", "main"); got != want {
			t.Errorf("%s: typed %q, want %q", name, got, want)
		}
		if got, want := g.log.kept(), []string{"screen.taken Mia main", "screen.returned Mia main"}; !slices.Equal(got, want) {
			t.Errorf("%s: rows %q, want %q", name, got, want)
		}
	}
}

func TestActivityListsEachChangeOfHandsOnTheScreenUnderItsBox(t *testing.T) {
	s := boxReady(lazyUp())
	s.add(min2(1, 0), domain.KindScreenTaken, domain.ScreenData{By: "mia", Box: domain.MainBox})
	s.add(min2(2, 0), domain.KindScreenReturned, domain.ScreenData{By: "mia", Box: domain.MainBox})
	v := buildRun(taskIn("145", domain.Running), s.rows, start.Add(min2(3, 0)))
	got := names(mainSteps(v))
	want := []string{"mia took over the screen of Box main", "mia handed back the screen of Box main"}
	if len(got) < 2 || !slices.Equal(got[len(got)-2:], want) {
		t.Fatalf("the Box's rows are %q, want them to end %q", got, want)
	}
	var html strings.Builder
	if err := ledger(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(html.String(), w) {
			t.Errorf("Activity lacks %q: %s", w, html.String())
		}
	}
}

// Everyone watching the Screen tab reads who has the screen; one who may steer has the button that takes it over, or
// hands it back while it is theirs.
func TestTheScreenStripSaysWhoHasTheScreenAndOffersTakeOverOrHandBack(t *testing.T) {
	main := []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}
	for name, c := range map[string]struct {
		v          runView
		held, hand string
	}{
		"nobody holds it":  {runView{ShellBoxes: main}, `data-held=""`, `data-mode="steer">Take over</button>`},
		"another holds it": {runView{ShellBoxes: main, ScreenHand: screenHand{Holder: "Mia"}}, `data-held="Mia has the screen."`, `data-mode="steer">Take over</button>`},
		"you hold it":      {runView{ShellBoxes: main, ScreenHand: screenHand{Holder: "Mia", Yours: true}}, `data-held="You have the screen."`, `data-mode="watch">Hand back</button>`},
		"you may not steer": {
			runView{ShellBoxes: main, Locked: "You may not change tasks on this repository.", ScreenHand: screenHand{Holder: "Mia"}},
			`data-held="Mia has the screen."`, "",
		},
	} {
		html := renderScreenPane(t, c.v)
		if !strings.Contains(html, c.held) {
			t.Errorf("%s: the strip lacks %s:\n%s", name, c.held, html)
		}
		if got := strings.Contains(html, `id="screenhand"`); got != (c.hand != "") || (c.hand != "" && !strings.Contains(html, c.hand)) {
			t.Errorf("%s: the strip's button, want %q:\n%s", name, c.hand, html)
		}
	}
}

// seatTasks serves task 41, which works in held Box 1, with its Box row and every change of hands kept since, as a
// store would: the rows a take-over on either page keeps are the rows the task page reads.
type seatTasks struct {
	linkTasks
	mu   sync.Mutex
	kept []domain.EventRow
}

func (l *seatTasks) EventsAfter(_ context.Context, _ domain.TaskID, after int64, _ int) ([]domain.EventRow, error) {
	if after > 0 {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return append(slices.Clone(l.rows), l.kept...), nil
}

func (l *seatTasks) Load(context.Context, domain.TaskID) (domain.Task, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.t
	t.LastSeq += int64(len(l.kept))
	return t, nil
}

func (l *seatTasks) RecordScreen(_ context.Context, _ domain.TaskID, kind domain.EventKind, d domain.ScreenData) (task.Outcome, error) {
	data, err := json.Marshal(d)
	if err != nil {
		return task.Outcome{}, fmt.Errorf("screen row: %w", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept = append(l.kept, domain.EventRow{Seq: int64(len(l.rows) + len(l.kept) + 1), Kind: kind, Data: data})
	return task.Outcome{}, nil
}

// oneScreenRig is a portal with kai's held Box api, id 1, running, and kai's task 41 working in it, whose screen both
// the Box page and the task page open.
func oneScreenRig(t *testing.T) (*entryRig, *typedTerms) {
	t.Helper()
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	k := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "kai@example.com", Name: "api", Host: "m1", State: domain.HeldBoxRunning, Task: "41", CreatedAt: at}}}
	in := domain.Task{
		ID: "41", Repo: domain.Repo{Host: "forge.example", Path: "acme/shop"}, Prompt: "Fix the cart", StartedBy: "kai@example.com",
		State: domain.Running, Runner: "m1", LastSeq: 1, CreatedAt: at, InBox: "box-1", Harness: "claude",
	}
	rows := []domain.EventRow{boxRowOf(1, "main", domain.BoxReady)}
	tasks, terms := &seatTasks{linkTasks: linkTasks{t: in, rows: rows}}, &typedTerms{}
	g := &entryRig{links: &heldLinks{}, shells: &echoShells{}}
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Tasks: tasks, ScreenLog: tasks, Terms: terms, Screens: &echoScreens{},
		HeldBoxes: k, BoxList: boxesOf{{Task: in, Rows: rows}}, Machines: entryHosts{},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.srv = httptest.NewServer(h)
	t.Cleanup(g.srv.Close)
	return g, terms
}

// takeOn opens a steering viewer as person on the Box page or the task page, and waits for the line it types the agent.
func takeOn(t *testing.T, g *entryRig, terms *typedTerms, page, person string, lines int) *websocket.Conn {
	t.Helper()
	path := map[string]string{"box": "/api/boxes/1/screen/address", "task": "/api/tasks/41/box-screen/address"}[page]
	code, addr := g.screenAddress(t, path, "steer", person)
	if code != http.StatusOK || addr == "" {
		t.Fatalf("%s's take-over on the %s page answered %d %q", person, page, code, addr)
	}
	c, _, err := dialFrame(t, g.srv.URL, addr)
	if err != nil {
		t.Fatal(err)
	}
	readMsg(t, c, websocket.MessageText)
	seatRig{terms: terms}.typedSoon(t, lines)
	return c
}

// One display has one take-over seat, whichever page takes it: a take-over on the Box page shows on the task page, a
// take-over on the task page shows on the Box page, and a second taker on the other page drops the first to watch. The
// task working in the Box is told each change of hands.
func TestTheBoxPageAndTheTaskPageShareOneSeatOnTheBoxScreen(t *testing.T) {
	for first, second := range map[string]string{"box": "task", "task": "box"} {
		g, terms := oneScreenRig(t)
		kai := takeOn(t, g, terms, first, "kai@example.com", 1)
		_, taskPage := g.do(t, http.MethodGet, "/tasks/41/screen", "text/html", "mia@example.com")
		wantIn(t, "the task page after a take-over on the "+first+" page", taskPage, "has the screen.")
		_, boxPage := g.do(t, http.MethodGet, "/boxes/1", "text/html", "mia@example.com")
		wantIn(t, "the Box page after a take-over on the "+first+" page", boxPage, "has the screen")
		takeOn(t, g, terms, second, "kai@example.com", 2)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if _, _, err := kai.Read(ctx); websocket.CloseStatus(err) != closeSeatTaken {
			t.Errorf("a take-over on the %s page left the %s page's seat open: read %v, want close %d", second, first, err, closeSeatTaken)
		}
		cancel()
		want := []string{domain.ScreenLine(domain.KindScreenTaken, "kai", "main"), domain.ScreenLine(domain.KindScreenTaken, "kai", "main")}
		if got := terms.typed(); !slices.Equal(got, want) {
			t.Errorf("first on the %s page, typed to task 41's agent %q, want %q", first, got, want)
		}
	}
}
