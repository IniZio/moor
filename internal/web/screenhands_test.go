package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

type handRows struct {
	mu   sync.Mutex
	kept []domain.ScreenData
	kind []domain.EventKind
}

func (l *handRows) RecordScreen(_ context.Context, _ domain.TaskID, kind domain.EventKind, d domain.ScreenData) (task.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept, l.kind = append(l.kept, d), append(l.kind, kind)
	return task.Outcome{}, nil
}

func screenRow(t *testing.T, seq int64, kind domain.EventKind, by domain.Person) domain.EventRow {
	t.Helper()
	data, err := json.Marshal(domain.ScreenData{By: by, Box: domain.MainBox})
	if err != nil {
		t.Fatal(err)
	}
	return domain.EventRow{Seq: seq, Kind: kind, Data: data}
}

// A screen the rows say is held, with no viewer on the replica that takes up the link, is handed back and the agent told.
func TestALinkTakenUpHandsBackAScreenWhoseViewerWentWithTheReplicaThatHeldIt(t *testing.T) {
	t.Parallel()
	taken := screenRow(t, 2, domain.KindScreenTaken, "Mia")
	back := []domain.ScreenData{{By: "Mia", Box: domain.MainBox, Why: screenRestarted}}
	told := []string{domain.ScreenLine(domain.KindScreenReturned, "Mia", domain.MainBox)}
	for name, c := range map[string]struct {
		rows   []domain.EventRow
		seated bool
		back   []domain.ScreenData
		told   []string
	}{
		"held, no viewer here": {rows: []domain.EventRow{taken}, back: back, told: told},
		"held, a viewer here":  {rows: []domain.EventRow{taken}, seated: true},
		"handed back already":  {rows: []domain.EventRow{taken, screenRow(t, 3, domain.KindScreenReturned, "Mia")}},
		"never taken":          {},
	} {
		terms, log, seat := &typedTerms{}, &handRows{}, &conversation.Keyboard{}
		if c.seated {
			seat.Join("7", "Mia", "Mia", true)
		}
		NewScreenHands(Config{}, Deps{Terms: terms, ScreenLog: log, ScreenSeat: seat, Tasks: screenTasks{t: domain.Task{ID: "7", State: domain.Running}, rows: c.rows}}).TookUp(context.Background(), []domain.TaskID{"7"})
		if !slices.Equal(log.kept, c.back) || slices.ContainsFunc(log.kind, func(k domain.EventKind) bool { return k != domain.KindScreenReturned }) {
			t.Errorf("%s: rows %v %+v, want returned %+v", name, log.kind, log.kept, c.back)
		}
		if got := terms.typed(); !slices.Equal(got, c.told) {
			t.Errorf("%s: typed %q, want %q", name, got, c.told)
		}
	}
}

// Any replica draws who holds the screen from the task's rows, though the steering viewer is on the one with the link.
func TestTheScreenStripReadsWhoHoldsTheScreenFromTheRowsOnAReplicaWithNoViewer(t *testing.T) {
	t.Parallel()
	s := newServer(Config{}, Deps{})
	rows := []domain.EventRow{screenRow(t, 1, domain.KindScreenTaken, "Ana"), screenRow(t, 2, domain.KindScreenTaken, "Mia")}
	as := func(p domain.Person) context.Context { return context.WithValue(context.Background(), personKey{}, p) }
	for name, c := range map[string]struct {
		rows []domain.EventRow
		as   domain.Person
		want screenHand
	}{
		"the newest taker":     {rows, "Mia", screenHand{Holder: "Mia", Yours: true}},
		"another person":       {rows, "Ana", screenHand{Holder: "Mia"}},
		"after the hand back":  {append(rows, screenRow(t, 3, domain.KindScreenReturned, "Mia")), "Mia", screenHand{}},
		"a screen never taken": {nil, "Mia", screenHand{}},
	} {
		if got := s.screenHandOf(as(c.as), c.rows); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// The strip's button says what the person saw; the rows decide whether it acts.
func TestTheHandButtonActsOnlyWhenTheRowsDisagreeWithWhatThePersonHas(t *testing.T) {
	t.Parallel()
	held := newHandsServer(t, []domain.EventRow{screenRow(t, 1, domain.KindScreenTaken, "Mia")})
	free := newHandsServer(t, nil)
	for name, c := range map[string]struct {
		g    handsServer
		saw  string
		want string
	}{
		"take what you hold":      {held, "take", `{"act":false}`},
		"hand back what you hold": {held, "back", `{"act":true}`},
		"take a free screen":      {free, "take", `{"act":true}`},
		"hand back a free screen": {free, "back", `{"act":false}`},
		"saw nothing":             {free, "own", "saw is take or back"},
	} {
		if got := c.g.call(t, http.MethodPost, "/api/tasks/7/box-screen/hand?saw="+c.saw, "Mia"); !strings.Contains(got, c.want) {
			t.Errorf("%s: answered %s, want %s", name, got, c.want)
		}
	}
}

type handsServer struct{ url string }

func newHandsServer(t *testing.T, rows []domain.EventRow) handsServer {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", ScreenKey: []byte("screen key")}, Deps{
		Terms: &typedTerms{}, Screens: &echoScreens{}, ScreenLog: &handRows{},
		Tasks: screenTasks{t: domain.Task{ID: "7", State: domain.Running, LastSeq: 100}, rows: rows},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return handsServer{url: srv.URL}
}

func (g handsServer) call(t *testing.T, method, path, person string) string {
	t.Helper()
	req, err := http.NewRequest(method, g.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-User", person)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// A task working in a held Box holds the Box's one screen seat, so a viewer seated there on the Box page keeps the screen
// held when the link is taken up.
func TestALinkTakenUpKeepsTheScreenOfAHeldBoxWhoseViewerIsHere(t *testing.T) {
	t.Parallel()
	terms, log, seat := &typedTerms{}, &handRows{}, &conversation.Keyboard{}
	seat.Join("box-1", "Mia", "Mia", true)
	boxes := &heldKeeper{boxes: []domain.Box{{ID: 1, Key: "box-1", Owner: "Mia", Name: "api", State: domain.HeldBoxRunning, Task: "7"}}}
	tasks := screenTasks{t: domain.Task{ID: "7", State: domain.Running, InBox: "box-1"}, rows: []domain.EventRow{screenRow(t, 2, domain.KindScreenTaken, "Mia")}}
	NewScreenHands(Config{}, Deps{Terms: terms, ScreenLog: log, ScreenSeat: seat, HeldBoxes: boxes, Tasks: tasks}).TookUp(context.Background(), []domain.TaskID{"7"})
	if len(log.kept) != 0 || len(terms.typed()) != 0 {
		t.Errorf("a screen held on its Box's seat was handed back: rows %+v, typed %q", log.kept, terms.typed())
	}
}
