package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// afterWake is each message and note of task 7 after the row that woke it, as "message: <text>" or "note: <text>".
func afterWake(t *testing.T, mem *tasktest.Memory) []string {
	t.Helper()
	var out []string
	woke := false
	for _, r := range mem.Events("7") {
		var d struct {
			Reason string `json:"reason"`
			Text   string `json:"text"`
		}
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		switch {
		case r.Kind == domain.KindState && d.Reason == domain.ReasonWoken:
			woke = true
		case woke && r.Kind == domain.KindMessage:
			out = append(out, "message: "+d.Text)
		case woke && r.Kind == domain.KindNote:
			out = append(out, "note: "+d.Text)
		}
	}
	if !woke {
		t.Fatal("no row says the task was woken")
	}
	return out
}

// aFault is a typing fault with no words for a person: its text holds an internal address that no page may show.
const aFault = "term.send of 7: write tcp 100.64.0.3:8443->100.64.0.9:51234: use of closed network connection"

// noAddress fails t when a row shows the address of aFault.
func noAddress(t *testing.T, rows []string) {
	t.Helper()
	for _, r := range rows {
		if strings.Contains(r, "100.64.0.3") || strings.Contains(r, "8443") {
			t.Errorf("the row %q shows an internal address", r)
		}
	}
}

// A line from the message box wakes an idle thread before it is typed. When typing it then fails with a fault, the line
// is still the person's row, a note beside it says in plain words why it did not reach the agent, and the person is
// told it failed.
func TestALineThatWakesAnIdleThreadAndIsNotTypedLeavesTheLineAndWhy(t *testing.T) {
	ctx := context.Background()
	clock := tasktest.NewClock(time.Date(2026, 12, 28, 10, 2, 10, 0, time.UTC))
	mem := tasktest.NewMemory()
	svc := idleThread(t, mem, clock)
	idle, err := mem.Load(ctx, "7")
	if err != nil {
		t.Fatal(err)
	}
	d := askDeps(&questions{}, &keyboard{err: errors.New(aFault)})
	d.Act, d.Messages, d.Notes, d.Tasks = svc, svc, svc, oneTask{t: idle}
	if code := typeLine(t, askServer(t, d), "Mia", "carry on"); code == http.StatusNoContent {
		t.Fatal("the line reads as typed")
	}
	want := []string{"message: carry on", "note: This line was not typed to the agent: " + conversation.AgentUnreached}
	got := afterWake(t, mem)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("after the wake the rows are %q, want %q", got, want)
	}
	noAddress(t, got)
	if got, _ := mem.Load(ctx, "7"); got.State != domain.Running {
		t.Errorf("the task is %s, want running until a turn begins or domain.TurnBeginsWithin passes", got.State)
	}
}

// An answer to an ask wakes an idle thread before it is typed. When typing it then fails with a fault, a note says in
// plain words that the answer did not reach the agent, and no second row repeats the answer.
func TestAnAnswerThatWakesAnIdleThreadAndIsNotTypedLeavesANoteOfWhy(t *testing.T) {
	ctx := context.Background()
	clock := tasktest.NewClock(time.Date(2026, 12, 28, 10, 2, 10, 0, time.UTC))
	mem := tasktest.NewMemory()
	svc := idleThread(t, mem, clock)
	idle, err := mem.Load(ctx, "7")
	if err != nil {
		t.Fatal(err)
	}
	q := &questions{list: []domain.Ask{{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue}}}
	d := askDeps(q, &keyboard{err: errors.New(aFault)})
	d.Act, d.Messages, d.Notes, d.Tasks = svc, svc, svc, oneTask{t: idle}
	if got := answerAs(t, askServer(t, d), "Mia", "answer", "yes"); got.Delivery != "failed" {
		t.Fatalf("the answer reads as %q, want failed", got.Delivery)
	}
	want := []string{"note: The answer to ask 1 was not typed to the agent: " + conversation.AgentUnreached}
	got := afterWake(t, mem)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("after the wake the rows are %q, want %q", got, want)
	}
	noAddress(t, got)
}

// The first key from the person at the keyboard of an idle thread wakes it, and a note says who, once and with no key.
func TestTheKeyThatWakesAnIdleThreadFromTheTerminalLeavesANoteOfWho(t *testing.T) {
	ctx := context.Background()
	clock := tasktest.NewClock(time.Date(2026, 12, 28, 10, 2, 10, 0, time.UTC))
	mem := tasktest.NewMemory()
	svc := idleThread(t, mem, clock)
	k := &conversation.Keyboard{}
	k.Join("7", "ann", "Ann", true)
	s := &server{deps: Deps{Act: svc, Notes: svc, Keyboard: k}}
	var session bytes.Buffer
	first, again := false, false
	for _, key := range []struct {
		b       string
		steered *bool
	}{{"/", &first}, {"x", &first}, {"y", &again}} {
		if err := s.pass(ctx, &session, "7", websocket.MessageBinary, []byte(key.b), key.steered); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"note: Woken from the terminal by Ann."}
	if got := afterWake(t, mem); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("after the wake the rows are %q, want %q", got, want)
	}
}

// The reply tool of a thread's task tells its agent that its Boxes stop domain.ParkAfter after its turn ends.
func TestTheReplyToolSaysBoxesStopAfterTheTurnEnds(t *testing.T) {
	tools, err := replyPortal(t, &heardReplies{}).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("When your turn ends and this task waits on a person, its Boxes fall asleep about %d minutes later, "+
		"so wait on a long command within the turn.", int(domain.ParkAfter/time.Minute))
	for _, tool := range tools.Tools {
		if tool.Name == "reply" && !strings.Contains(tool.Description, want) {
			t.Errorf("the reply tool's description %q lacks %q", tool.Description, want)
		}
	}
}
