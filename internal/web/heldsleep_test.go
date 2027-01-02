package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

func (k *heldKeeper) MakeBoxFor(_ context.Context, owner domain.Person, name string, after time.Duration, repo domain.Repo, host domain.RunnerID) (domain.Box, error) {
	asked := fmt.Sprintf("make %s %s after %v", owner, name, after)
	if repo != (domain.Repo{}) {
		asked += " for " + repo.String()
	}
	if host != "" {
		asked += " on " + string(host)
	}
	k.asked = append(k.asked, asked)
	if k.err != nil {
		return domain.Box{}, k.err
	}
	b := domain.Box{ID: 2, Key: domain.HeldBoxKey(2), Owner: owner, Name: domain.BoxName(name), Host: "m1", Repo: repo, State: domain.HeldBoxCreating, SleepAfter: after}
	k.boxes = append(k.boxes, b)
	return b, nil
}

func (k *heldKeeper) SleepHeldBox(_ context.Context, by domain.Person, ref string) error {
	k.asked = append(k.asked, "sleep "+string(by)+" "+ref)
	return k.err
}

func (k *heldKeeper) StartHeldBox(_ context.Context, by domain.Person, ref string) error {
	k.asked = append(k.asked, "start "+string(by)+" "+ref)
	return k.err
}

func (k *heldKeeper) WakeBox(_ context.Context, key domain.TaskID) error {
	k.asked = append(k.asked, "wake "+string(key))
	return k.err
}

func (*heldKeeper) BoxUsed(context.Context, domain.TaskID) {}

// usedKeeper is heldKeeper that tells each use on used, as a carried connection notes it beside the test.
type usedKeeper struct {
	*heldKeeper
	used chan domain.TaskID
}

func (k usedKeeper) BoxUsed(_ context.Context, key domain.TaskID) {
	select {
	case k.used <- key:
	default:
	}
}

// next is the next use noted within wait, empty for none.
func (k usedKeeper) next(wait time.Duration) domain.TaskID {
	select {
	case key := <-k.used:
		return key
	case <-time.After(wait):
		return ""
	}
}

func TestABoxIsMadeWithTheSleepAfterAskedUpToTwelveHours(t *testing.T) {
	for body, want := range map[string]string{
		`{"name":"api","sleep_after":"90m"}`:   "make kai@example.com api after 1h30m0s",
		`{"name":"api","sleep_after":"never"}`: "make kai@example.com api after 0s",
		`{"name":"api","sleep_after":0}`:       "make kai@example.com api after 0s",
	} {
		k := &heldKeeper{}
		if w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", body, "kai@example.com"); w.Code != http.StatusCreated || !slices.Equal(k.asked, []string{want}) {
			t.Errorf("%s: %d %s, asked %v, want %q", body, w.Code, w.Body, k.asked, want)
		}
	}
	k := &heldKeeper{}
	w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", `{"name":"api","sleep_after":"13h"}`, "kai@example.com")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "A Box sleeps after 5 minutes to 12 hours without use") || len(k.asked) != 0 {
		t.Fatalf("13h: %d %s, asked %v, want 400 and no make", w.Code, w.Body, k.asked)
	}
}

func TestTheOwnerSleepsAndStartsABoxTwiceAndAnotherPersonReadsWhy(t *testing.T) {
	k := kaisBox()
	h := heldServer(t, k)
	for _, act := range []string{"sleep", "start", "sleep", "start"} {
		if w := ask(h, http.MethodPost, "/api/boxes/1/"+act, "", "kai@example.com"); w.Code != http.StatusNoContent {
			t.Fatalf("kai's %s: %d %s, want 204", act, w.Code, w.Body)
		}
	}
	k.err = fmt.Errorf("sleep Box box-1: %w", domain.ErrNotBoxOwner)
	w := ask(h, http.MethodPost, "/api/boxes/1/sleep", "", "Mia")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Only the person who made this Box can change it.") {
		t.Fatalf("Mia's sleep: %d %s, want 403 and its sentence", w.Code, w.Body)
	}
	k.err = fmt.Errorf("wake Box box-1: %w", domain.BoxRefusal("No free slot to wake Box api. engine-03's 4 slots are held by 4 running tasks."))
	if w := ask(h, http.MethodPost, "/api/boxes/1/start", "", "kai@example.com"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "No free slot to wake Box api.") {
		t.Fatalf("a start on a full host: %d %s, want 409 and the sentence", w.Code, w.Body)
	}
}

// talkLinks is heldLinks whose Box speaks first, as an SSH server does, and reads nothing back.
type talkLinks struct{ heldLinks }

func (l *talkLinks) BoxSSH(_ context.Context, id domain.TaskID, name domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	l.asked = append(l.asked, sshAsked(id, name, key, resume))
	a, b := net.Pipe()
	go func() {
		_, _ = b.Write([]byte("SSH-2.0-box\r\n"))
		_, _ = io.Copy(io.Discard, b)
	}()
	return a, nil
}

func dialHeld(t *testing.T, srv *httptest.Server) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	h := http.Header{"X-User": {"kai@example.com"}}
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+sshPath("api.moor"), &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		return nil, resp, fmt.Errorf("dial ssh api.moor: %w", err)
	}
	return c, resp, nil
}

// An open ssh connection keeps the held Box awake: it notes a use when it opens and again each tick while it stays
// open, though no byte crosses it, and none once it closes, so the Box sleeps after its sleep_after from then.
func TestAnOpenSSHIntoAnAsleepBoxWakesItAndNotesUseUntilItCloses(t *testing.T) {
	k := kaisBox()
	k.boxes[0].State = domain.HeldBoxAsleep
	l := &talkLinks{}
	used := usedKeeper{heldKeeper: k, used: make(chan domain.TaskID, 64)}
	srv := openUseServer(t, used, l, &echoShells{})
	c, _, err := dialHeld(t, srv)
	if err != nil {
		t.Fatalf("ssh into the asleep Box: %v", err)
	}
	if _, got, err := c.Read(context.Background()); err != nil || string(got) != "SSH-2.0-box\r\n" {
		t.Fatalf("the Box's banner came as %q %v", got, err)
	}
	if !slices.Equal(k.asked, []string{"wake box-1"}) || len(l.asked) != 1 {
		t.Fatalf("asked %v and carried %v, want one wake, then the connection", k.asked, l.asked)
	}
	usedWhileOpen(t, used, c)
}

// An open portal shell keeps the held Box awake as an open ssh connection does.
func TestAnOpenShellInAHeldBoxNotesUseUntilItCloses(t *testing.T) {
	used := usedKeeper{heldKeeper: kaisBox(), used: make(chan domain.TaskID, 64)}
	srv := openUseServer(t, used, &heldLinks{}, &echoShells{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/boxes/api/shell", &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {"kai@example.com"}}})
	if err != nil {
		t.Fatalf("open a shell in Box api: %v", err)
	}
	usedWhileOpen(t, used, c)
}

// openLinks hold a host's link and carry ssh into its Boxes.
type openLinks interface {
	Terminals
	BoxSSHs
}

// openUseServer is a portal whose open connections into a held Box note its use every 5 milliseconds.
func openUseServer(t *testing.T, used usedKeeper, l openLinks, shells BoxShells) *httptest.Server {
	t.Helper()
	s, err := New(Config{UserHeader: "X-User", UseEvery: 5 * time.Millisecond}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: used, Terms: l, SSH: l, Shells: shells})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv
}

// usedWhileOpen checks that c, open and silent, notes the use of box-1 again and again, and none once it closes.
func usedWhileOpen(t *testing.T, used usedKeeper, c *websocket.Conn) {
	t.Helper()
	for i := range 3 {
		if key := used.next(5 * time.Second); key != "box-1" {
			t.Fatalf("use %d of the open connection, with no byte sent, came as %q, want box-1", i+1, key)
		}
	}
	_ = c.CloseNow()
	for used.next(200*time.Millisecond) != "" {
	}
	if key := used.next(200 * time.Millisecond); key != "" {
		t.Fatalf("the closed connection noted a use of %s", key)
	}
}

// An ssh into a Box whose row runs goes straight to its host; only a host that finds it asleep has it started.
func TestSSHToARunningBoxAsksNoWake(t *testing.T) {
	k := kaisBox()
	l := &talkLinks{}
	s, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: k, Terms: l, SSH: l})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	c, _, err := dialHeld(t, srv)
	if err != nil {
		t.Fatalf("ssh into the running Box: %v", err)
	}
	defer func() { _ = c.CloseNow() }()
	if len(k.asked) != 0 {
		t.Fatalf("asked %v, want no wake before the connection", k.asked)
	}
}

func TestSSHToAnAsleepBoxOnAFullHostReadsTheSentence(t *testing.T) {
	k := kaisBox()
	k.boxes[0].State = domain.HeldBoxAsleep
	want := "No free slot to wake Box api. engine-03's 4 slots are held by 4 running tasks."
	k.err = fmt.Errorf("wake Box box-1: %w", domain.BoxRefusal(want))
	l := &heldLinks{}
	w := get(heldSSHServer(t, k, l), sshPath("api.moor"), "", "kai@example.com")
	if w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != want || len(l.asked) != 0 {
		t.Fatalf("ssh on a full host: %d %q, carried %v, want 409 %q", w.Code, w.Body, l.asked, want)
	}
}

func TestAnAsleepHeldBoxReadsHowToWakeItForItsOwnerAlone(t *testing.T) {
	k := kaisBox()
	k.boxes[0].SleepAfter = time.Hour
	asleep := k.boxes[0]
	asleep.ID, asleep.Key, asleep.Name, asleep.State = 3, "box-3", "web", domain.HeldBoxAsleep
	k.boxes = append(k.boxes, asleep)
	h := heldServer(t, k)
	type box struct {
		Name, State, SSH string
		SleepAfter       string `json:"sleep_after"`
	}
	for person, want := range map[string][]box{
		"kai@example.com": {{"api", "running", "api.moor", "1h"}, {"web", "asleep", "web.moor", "1h"}},
		"Mia":             {{"api", "running", "", "1h"}, {"web", "asleep", "", "1h"}},
	} {
		var got struct{ Boxes []box }
		if err := json.Unmarshal(get(h, "/api/boxes", "", person).Body.Bytes(), &got); err != nil || !slices.Equal(got.Boxes[4:], want) {
			t.Errorf("%s reads %+v %v, want %+v", person, got.Boxes[4:], err, want)
		}
	}
	mine := get(h, "/boxes", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's Boxes page", mine, "ssh web.moor or Start wakes it.", `hx-post="/api/boxes/1/sleep"`, `hx-post="/api/boxes/3/start"`,
		"A Box you make here holds a slot of its host while it runs, and sleeps after an hour without use.")
	other := get(h, "/boxes", "text/html", "Mia").Body.String()
	for _, not := range []string{"Start wakes it", "/api/boxes/1/sleep", "/api/boxes/3/start", "ssh web.moor"} {
		if strings.Contains(other, not) {
			t.Errorf("Mia's page shows %q", not)
		}
	}
}

func TestABoxItsOwnerPutToSleepReadsThatStartWakesIt(t *testing.T) {
	k := kaisBox()
	k.boxes[0].State, k.boxes[0].Reason = domain.HeldBoxAsleep, domain.SleptByHand
	h := heldServer(t, k)
	mine := get(h, "/boxes", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's Boxes page", mine, "Start wakes it.")
	if strings.Contains(mine, "or Start wakes it") || strings.Contains(mine, domain.SleptByHand) {
		t.Error("the Box its owner put to sleep reads that ssh wakes it, or its mark")
	}
	var got struct{ Boxes []struct{ Name, Note string } }
	if err := json.Unmarshal(get(h, "/api/boxes", "", "kai@example.com").Body.Bytes(), &got); err != nil || !slices.ContainsFunc(got.Boxes, func(b struct{ Name, Note string }) bool {
		return b.Name == "api" && b.Note == "Start wakes it."
	}) {
		t.Errorf("box_list reads %+v %v, want api's note %q", got.Boxes, err, "Start wakes it.")
	}
}

// Its owner put api to sleep, so ssh into it is refused and the row offers Start and Delete; web slept after no use, so
// ssh wakes it and its ssh line stays.
func TestABoxItsOwnerPutToSleepOffersNoSSHLineAndOneAsleepAfterNoUseKeepsIt(t *testing.T) {
	k := kaisBox()
	k.boxes[0].State, k.boxes[0].Reason = domain.HeldBoxAsleep, domain.SleptByHand
	web := k.boxes[0]
	web.ID, web.Key, web.Name, web.Reason = 3, "box-3", "web", ""
	k.boxes = append(k.boxes, web)
	mine := get(heldServer(t, k), "/boxes", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's Boxes page", mine, `hx-post="/api/boxes/1/start"`, `hx-delete="/api/boxes/1"`, "ssh web.moor", "Copy ssh web.moor")
	for _, not := range []string{"ssh api.moor", "Copy ssh api.moor"} {
		if strings.Contains(mine, not) {
			t.Errorf("the page of the Box its owner put to sleep shows %q", not)
		}
	}
}

func TestAnAsleepHeldBoxThatCouldNotWakeReadsWhyAndThatStartTriesAgain(t *testing.T) {
	k := kaisBox()
	k.boxes[0].State, k.boxes[0].Reason = domain.HeldBoxAsleep, "the disk is full"
	h := heldServer(t, k)
	wantIn(t, "kai's Boxes page", get(h, "/boxes", "text/html", "kai@example.com").Body.String(),
		"Could not wake: the disk is full. ssh api.moor or Start tries again.")
	other := get(h, "/boxes", "text/html", "Mia").Body.String()
	wantIn(t, "Mia's Boxes page", other, "the disk is full")
	if strings.Contains(other, "Could not wake") || strings.Contains(other, "tries again") {
		t.Error("Mia's page tells her to wake kai's Box")
	}
}
