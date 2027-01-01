package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
)

// Mia steers task 7's terminal through the replica without its link. The replica with the link, whose machine control
// reads the same keyboard, holds her seat and hears that she is in the middle of a line, and lets both go once her
// terminal closes; the replica without the link keeps neither.
func TestKeysTypedThroughTheReplicaWithoutTheLinkMeetTheKeyboardOfTheOneWithIt(t *testing.T) {
	far, near := &conversation.Keyboard{}, &conversation.Keyboard{}
	hd := askDeps(&questions{}, steerable{&keyboard{}})
	hd.Keyboard = far
	holder := askServer(t, hd)
	nd := askDeps(&questions{}, farTerms{holder: holder.URL})
	nd.Keyboard = near
	mia := steerAs(t, askServer(t, nd), "Mia")
	if err := mia.Write(context.Background(), websocket.MessageBinary, []byte("half-a-line")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Mia in the middle of a line on the replica with the link", func() bool { return far.Typing("7") })
	if person, _ := far.Holder("7"); person != "Mia" || near.Typing("7") {
		t.Fatalf("the seat on the replica with the link is %q, typing on the one without: %v", person, near.Typing("7"))
	}
	_ = mia.Close(websocket.StatusNormalClosure, "")
	eventually(t, "Mia's seat let go", func() bool { person, _ := far.Holder("7"); return person == "" && !far.Typing("7") })
	if person, _ := near.Holder("7"); person != "" {
		t.Errorf("the replica without the link holds a seat for %q", person)
	}
}

// On the replica without the link a stream step asks the other none, and a page draw asks once and names Mia.
func TestAPageDrawOnTheReplicaWithoutTheLinkAsksTheKeyboardAndAStreamStepDoesNot(t *testing.T) {
	var asked atomic.Int32
	link := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/terminal/7/keyboard" {
			asked.Add(1)
		}
		writeJSON(w, http.StatusOK, seatAnswer{Person: "Mia", Name: "Mia"})
	}))
	t.Cleanup(link.Close)
	cfg := Config{UserHeader: "X-User", InternalSecret: "s3cret"}
	task := taskIn("7", domain.Running)
	task.Runner = ""
	nd := Deps{Tasks: linkTasks{t: task}, Terms: farTerms{holder: link.URL}}
	f := &runFeed{s: newServer(cfg, nd), id: "7", page: true}
	for range 3 {
		if err := f.step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("stream steps asked the replica with the link %d times, want 0", n)
	}
	h, err := New(cfg, nd)
	if err != nil {
		t.Fatal(err)
	}
	named := strings.Contains(taskPageAs(t, deadlineServer(t, h), "Ana"), "Mia has the keyboard.")
	if n := asked.Load(); n != 1 || !named {
		t.Errorf("a page draw asked the replica with the link %d times, want 1; Ana's page names Mia: %v", n, named)
	}
}

func taskPageAs(t *testing.T, srv *httptest.Server, person string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/tasks/7", http.NoBody)
	req.Header.Set("X-User", person)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	page, _ := io.ReadAll(resp.Body)
	return string(page)
}
