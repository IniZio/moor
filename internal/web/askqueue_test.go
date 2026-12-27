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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const leeQueued = "Reply saved. It is typed when Lee lets go of the keyboard."

type steerable struct{ *keyboard }

func (steerable) TermAttach(context.Context, domain.TaskID, wire.TermAttach) (io.ReadWriteCloser, error) {
	here, there := net.Pipe()
	go func() {
		_, _ = io.Copy(io.Discard, there)
		_ = there.Close()
	}()
	return here, nil
}

// steerAs attaches person to task 7's terminal to steer, and returns once they hold the keyboard.
func steerAs(t *testing.T, srv *httptest.Server, person string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/tasks/7/terminal?mode=steer", &websocket.DialOptions{HTTPHeader: http.Header{"X-User": {person}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var n conversation.Notice
		if json.Unmarshal(b, &n) == nil && n.Seat == conversation.SeatSteer {
			return c
		}
	}
}

func postAsk(t *testing.T, srv *httptest.Server, person string, n int, path, answer string) (int, jsonAsk) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"answer": answer})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/tasks/7/asks/"+strconv.Itoa(n)+"/"+path, strings.NewReader(string(b)))
	req.Header.Set("X-User", person)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got jsonAsk
	body, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(body, &got)
	return resp.StatusCode, got
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnAnswerGivenWhileAnotherPersonSteersIsTypedOnceInAnswerOrderWhenTheyLetGo(t *testing.T) {
	q, k := &questions{}, &keyboard{}
	srv := askServer(t, askDeps(q, steerable{k}))
	callTool(t, srv, "ask", map[string]any{"question": "Which greeting?"})
	callTool(t, srv, "ask", map[string]any{"question": "Which port?"})
	lee := steerAs(t, srv, "Lee")
	for _, a := range []struct {
		person string
		n      int
		path   string
	}{{"Mia", 2, "answer"}, {"Ann", 1, "answer"}, {"Mia", 2, "deliver"}} {
		answer := map[int]string{1: "howdy", 2: "use port 8080"}[a.n]
		if code, got := postAsk(t, srv, a.person, a.n, a.path, answer); code != http.StatusOK || got.Delivery != "due" || got.Undelivered != leeQueued {
			t.Fatalf("%s's %s of ask %d while Lee steers: %d %+v", a.person, a.path, a.n, code, got)
		}
	}
	if typed := k.typed(); len(typed) != 0 {
		t.Fatalf("typed while Lee steers: %q", typed)
	}
	_ = lee.Close(websocket.StatusNormalClosure, "")
	want := []string{"moor answer to ask 2: use port 8080", "moor answer to ask 1: howdy"}
	eventually(t, "both answers typed", func() bool { return len(k.typed()) == 2 })
	if typed := k.typed(); !slices.Equal(typed, want) || q.at(0).Delivery != domain.AnswerDelivered || q.at(1).Delivery != domain.AnswerDelivered {
		t.Fatalf("typed %q, asks %+v %+v", typed, q.at(0), q.at(1))
	}
	if code, _ := postAsk(t, srv, "Mia", 2, "deliver", ""); code != http.StatusConflict || !slices.Equal(k.typed(), want) {
		t.Errorf("a resend of a typed answer: %d, typed %q", code, k.typed())
	}
}

func TestAnAnswerOnOneReplicaIsTypedWhenThePersonLetsGoOnTheReplicaThatHoldsTheLink(t *testing.T) {
	q, k := &questions{}, &keyboard{}
	holder := askServer(t, askDeps(q, steerable{k}))
	near := askServer(t, askDeps(q, farTerms{holder: holder.URL}))
	callTool(t, near, "ask", map[string]any{"question": "Which greeting?"})
	lee := steerAs(t, holder, "Lee")
	if code, got := postAsk(t, near, "Mia", 1, "answer", "howdy"); code != http.StatusOK || got.Delivery != "due" || got.Undelivered != leeQueued {
		t.Fatalf("answer on the other replica while Lee steers: %d %+v", code, got)
	}
	_ = lee.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the answer typed", func() bool { return len(k.typed()) == 1 })
	if typed := k.typed(); typed[0] != "moor answer to ask 1: howdy" || q.at(0).Delivery != domain.AnswerDelivered {
		t.Errorf("typed %q, ask %+v", typed, q.at(0))
	}
}

// An answer an older replica kept as refused while someone steered is not typed on letting go; a person sends it again.
func TestAnAnswerAnOlderReplicaRefusedIsSentAgainByAPersonOnly(t *testing.T) {
	q, k := &questions{}, &keyboard{}
	older := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Lee has the keyboard."})
	}))
	t.Cleanup(older.Close)
	near := askServer(t, askDeps(q, farTerms{holder: older.URL}))
	callTool(t, near, "ask", map[string]any{"question": "Which greeting?"})
	if code, got := postAsk(t, near, "Mia", 1, "answer", "howdy"); code != http.StatusOK || got.Delivery != "failed" || got.Undelivered != "Lee has the keyboard." {
		t.Fatalf("answer through an older holder while Lee steers: %d %+v", code, got)
	}
	kb := &conversation.Keyboard{}
	deps := askDeps(q, steerable{k})
	deps.Keyboard = kb
	holder := askServer(t, deps)
	_ = steerAs(t, holder, "Lee").Close(websocket.StatusNormalClosure, "")
	eventually(t, "Lee let go of the keyboard", func() bool { _, name := kb.Holder("7"); return name == "" })
	callTool(t, holder, "ask", map[string]any{"question": "Which port?"})
	if code, got := postAsk(t, holder, "Mia", 2, "answer", "8080"); code != http.StatusOK || got.Delivery != "delivered" {
		t.Fatalf("a later answer: %d %+v", code, got)
	}
	if typed := k.typed(); !slices.Equal(typed, []string{"moor answer to ask 2: 8080"}) {
		t.Fatalf("typed %q, want only the later answer", typed)
	}
	if code, got := postAsk(t, holder, "Mia", 1, "deliver", ""); code != http.StatusOK || got.Delivery != "delivered" || len(k.typed()) != 2 {
		t.Errorf("sent again: %d %+v, typed %q", code, got, k.typed())
	}
}

// An answer queued while the runner restarts fails as the runner reconnecting on letting go, until a person sends it again.
func TestAnAnswerQueuedWhileTheRunnerRestartsIsTypedOnceAPersonSendsItAgain(t *testing.T) {
	q, k := &questions{}, &keyboard{}
	srv := askServer(t, askDeps(q, steerable{k}))
	callTool(t, srv, "ask", map[string]any{"question": "Which port?"})
	lee := steerAs(t, srv, "Lee")
	if code, got := postAsk(t, srv, "Mia", 1, "answer", "8080"); code != http.StatusOK || got.Delivery != "due" {
		t.Fatalf("answer while Lee steers: %d %+v", code, got)
	}
	k.mu.Lock()
	k.err = fmt.Errorf("terminal of 7: its machine is not linked: %w", domain.ErrNoSession)
	k.mu.Unlock()
	_ = lee.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the answer kept as failed", func() bool { return q.at(0).Delivery == domain.AnswerUndelivered })
	if a := q.at(0); a.Undelivered != conversation.RunnerReconnecting {
		t.Fatalf("ask %+v", a)
	}
	k.mu.Lock()
	k.err = nil
	k.mu.Unlock()
	if code, got := postAsk(t, srv, "Mia", 1, "deliver", ""); code != http.StatusOK || got.Delivery != "delivered" || !slices.Equal(k.typed(), []string{"moor answer to ask 1: 8080"}) {
		t.Errorf("sent again once the runner is back: %d %+v, typed %q", code, got, k.typed())
	}
}

func TestADecidedProposalIsTypedOnceWhenTheKeyboardIsFreeAndQueuedWhileAnotherPersonSteers(t *testing.T) {
	proposal := func() *questions {
		return &questions{list: []domain.Ask{{ID: 1, Task: "7", Key: "p", Kind: domain.AskPropose, Text: "Read the docs", Spec: &domain.SpecChange{File: "task/7", Base: 1, Text: "x"}}}}
	}
	line := "moor answer to ask 1: Applied: v2 of this task's stored prompt is saved, and this run has its access now: Adds read on example-org/docs-site."
	k := &keyboard{}
	free := askServer(t, askDeps(proposal(), k))
	if got := answerAs(t, free, "Mia", "answer", "Apply"); got.Delivery != "delivered" || !slices.Equal(k.typed(), []string{line}) {
		t.Fatalf("with the keyboard free: %+v, typed %q", got, k.typed())
	}
	k = &keyboard{}
	held := askServer(t, askDeps(proposal(), steerable{k}))
	lee := steerAs(t, held, "Lee")
	if code, got := postAsk(t, held, "Mia", 1, "answer", "Apply"); code != http.StatusOK || got.Delivery != "due" || got.Undelivered != leeQueued || len(k.typed()) != 0 {
		t.Fatalf("while Lee steers: %d %+v, typed %q", code, got, k.typed())
	}
	_ = lee.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the decision typed", func() bool { return len(k.typed()) == 1 })
	if typed := k.typed(); !slices.Equal(typed, []string{line}) {
		t.Errorf("typed %q, want the decision once", typed)
	}
}
