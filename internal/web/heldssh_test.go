package web

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
)

// heldSSHKey is the public half a person's moor ssh sends.
const heldSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// heldLinks holds the link of every host here, or answers err, and keeps the Boxes it was asked to carry ssh into.
type heldLinks struct {
	sessionless
	holderErr error
	asked     []string
}

func (l *heldLinks) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", l.holderErr == nil, l.holderErr
}

func (l *heldLinks) BoxSSH(_ context.Context, id domain.TaskID, name domain.BoxName, key string, resume bool) (io.ReadWriteCloser, error) {
	l.asked = append(l.asked, sshAsked(id, name, key, resume))
	a, b := net.Pipe()
	go func() { _, _ = io.Copy(b, b) }()
	return a, nil
}

func sshAsked(id domain.TaskID, name domain.BoxName, key string, resume bool) string {
	asked := string(id) + " " + string(name) + " " + key
	if resume {
		asked += " resume"
	}
	return asked
}

func heldSSHServer(t *testing.T, k *heldKeeper, l *heldLinks) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: k, Terms: l, SSH: l})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func sshPath(name string) string {
	return "/api/ssh/" + name + "?" + url.Values{"key": {heldSSHKey}}.Encode()
}

func TestTheOwnerEntersTheirHeldBoxByItsName(t *testing.T) {
	l := &heldLinks{}
	srv := httptest.NewServer(heldSSHServer(t, kaisBox(), l))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{"X-User": {"kai@example.com"}}
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+sshPath("api.moor"), &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		b := []byte{}
		if resp != nil {
			b, _ = io.ReadAll(resp.Body)
		}
		t.Fatalf("kai's ssh api.moor: %v %s", err, b)
	}
	defer func() { _ = c.CloseNow() }()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("SSH-2.0-x\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Read(ctx); err != nil || string(got) != "SSH-2.0-x\r\n" {
		t.Fatalf("the bytes came back as %q %v", got, err)
	}
	if want := "box-1 main " + heldSSHKey; len(l.asked) != 1 || l.asked[0] != want {
		t.Fatalf("carried ssh into %v, want %q", l.asked, want)
	}
}

// Another person's Box of the name and a name nobody holds read the same, so a name tells nothing.
func TestAHeldBoxNameThatIsNotYoursReadsAsNoBox(t *testing.T) {
	l := &heldLinks{}
	h := heldSSHServer(t, kaisBox(), l)
	for _, c := range []struct{ name, person string }{{"api.moor", "Mia"}, {"nope.moor", "kai@example.com"}} {
		w := get(h, sshPath(c.name), "", c.person)
		if w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != "no Box "+c.name+", or you may not enter it" {
			t.Errorf("%s ssh %s: %d %q", c.person, c.name, w.Code, w.Body)
		}
	}
	if len(l.asked) != 0 {
		t.Fatalf("carried ssh into %v", l.asked)
	}
}

func TestAHeldBoxThatDoesNotRunSaysWhyInOneSentence(t *testing.T) {
	for state, want := range map[domain.HeldBoxState]string{
		domain.HeldBoxCreating: "Box api is still being made, so it cannot be entered yet.",
		domain.HeldBoxFailed:   "Box api failed and cannot be entered: the Box image could not be pulled.",
		domain.HeldBoxStopped:  "Box api is stopped and cannot be entered now.",
	} {
		k := kaisBox()
		k.boxes[0].State, k.boxes[0].Reason = state, "the Box image could not be pulled."
		l := &heldLinks{}
		w := get(heldSSHServer(t, k, l), sshPath("api.moor"), "", "kai@example.com")
		if w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != want || len(l.asked) != 0 {
			t.Errorf("%s: %d %q, carried %v, want 409 %q", state, w.Code, w.Body, l.asked, want)
		}
	}
}

func TestAHeldBoxWhoseHostIsAwayNamesTheHost(t *testing.T) {
	l := &heldLinks{holderErr: domain.ErrLinkMoving}
	w := get(heldSSHServer(t, kaisBox(), l), sshPath("api.moor"), "", "kai@example.com")
	want := "Box api cannot be entered now, since its host engine-03 is away."
	if w.Code != http.StatusServiceUnavailable || strings.TrimSpace(w.Body.String()) != want {
		t.Fatalf("ssh with the host away: %d %q, want 503 %q", w.Code, w.Body, want)
	}
}

func TestOnlyTheOwnerSeesARunningHeldBoxsSSHName(t *testing.T) {
	h := heldServer(t, kaisBox())
	for person, want := range map[string]string{"kai@example.com": "api.moor", "Mia": ""} {
		var got struct{ Boxes []heldJSON }
		w := get(h, "/api/boxes", "", person)
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Boxes[4].SSH != want {
			t.Errorf("%s sees ssh %q %v, want %q", person, got.Boxes[4].SSH, err, want)
		}
	}
	mine := get(h, "/boxes", "text/html", "kai@example.com").Body.String()
	wantIn(t, "kai's Boxes page", mine, "ssh api.moor", `aria-label="Copy ssh api.moor"`)
	if other := get(h, "/boxes", "text/html", "Mia").Body.String(); strings.Contains(other, "ssh api.moor") {
		t.Error("Mia's page shows kai's ssh name")
	}
	asleep := kaisBox()
	asleep.boxes[0].State = domain.HeldBoxAsleep
	if page := get(heldServer(t, asleep), "/boxes", "text/html", "kai@example.com").Body.String(); !strings.Contains(page, "ssh api.moor") {
		t.Error("an asleep held Box shows no ssh name, which wakes it")
	}
}

func TestMakingABoxNamedAsATasksSSHNameIsRefusedInOneSentence(t *testing.T) {
	k := &heldKeeper{err: domain.ErrTaskSSHName}
	w := ask(heldServer(t, k), http.MethodPost, "/api/boxes", `{"name":"t12"}`, "kai@example.com")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), domain.ErrTaskSSHName.Error()) {
		t.Fatalf("make t12: %d %s", w.Code, w.Body)
	}
}
