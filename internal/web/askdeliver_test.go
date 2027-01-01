package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/conversation"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// questions keeps task 7's asks as the portal does: one per key, answered once, with how its answer was typed.
type questions struct {
	asksIface
	mu   sync.Mutex
	list []domain.Ask
}

func (q *questions) Ask(_ context.Context, id domain.TaskID, _ string, in domain.Ask) (domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.IndexFunc(q.list, func(a domain.Ask) bool { return a.Key == in.Key }); i >= 0 {
		return q.list[i], nil
	}
	in.ID, in.Task = int64(len(q.list)+1), id
	q.list = append(q.list, in)
	return in, nil
}

func (q *questions) List(context.Context, domain.TaskID) ([]domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.list), nil
}

func (q *questions) Answer(_ context.Context, _ domain.TaskID, ask int64, answer string, by domain.Person, _ domain.Sight) (domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a := &q.list[ask-1]
	a.Answered, a.Answer, a.By, a.AnsweredAt = true, answer, by, time.Now()
	if a.Spec != nil {
		a.Decision, a.Delivery = a.Decided(answer, a.Spec.Base+1, domain.AppliedReach{Grants: []string{"Adds read on example-org/docs-site"}}), domain.AnswerDue
	}
	return *a, nil
}

func (q *questions) Claim(_ context.Context, _ domain.TaskID, ask int64) (domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a := &q.list[ask-1]
	if !a.Answered || (a.Delivery != domain.AnswerDue && a.Delivery != domain.AnswerUndelivered) {
		return *a, fmt.Errorf("ask %d: %w: its answer is typed already", ask, domain.ErrRefused)
	}
	a.Delivery, a.Undelivered = domain.AnswerDelivered, ""
	return *a, nil
}

func (q *questions) Deliver(_ context.Context, _ domain.TaskID, ask int64, d domain.AnswerDelivery, why string) (domain.Ask, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	a := &q.list[ask-1]
	a.Delivery, a.Undelivered = d, why
	return *a, nil
}

func (q *questions) at(i int) domain.Ask {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.list[i]
}

// keyboard is task 7's terminal on this replica: it keeps each line typed, or fails with err.
type keyboard struct {
	mu    sync.Mutex
	lines []string
	err   error
	// held has the runner hold each line for an agent that is not ready for input.
	held bool
	// noted are the ids of the held lines typed that the keyboard noted out.
	noted []string
}

func (*keyboard) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (*keyboard) TermAttach(context.Context, domain.TaskID, wire.TermAttach) (io.ReadWriteCloser, error) {
	return nil, domain.ErrNoSession
}

func (*keyboard) Screen(context.Context, domain.TaskID, int) (string, error) { return "", nil }

func (*keyboard) ToolsListed(context.Context, domain.TaskID, string) error { return nil }

func (k *keyboard) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return "", k.err
	}
	k.lines = append(k.lines, text)
	if k.held {
		return domain.HeldScreen, nil
	}
	return "", nil
}

// TypeHeld types a held line as Type does and notes it out when it went in.
func (k *keyboard) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	waits, err := k.Type(ctx, id, text, line)
	if err == nil && waits == "" {
		k.mu.Lock()
		k.noted = append(k.noted, line)
		k.mu.Unlock()
	}
	return waits, err
}

func (k *keyboard) typed() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.lines)
}

type openSteer struct{ TaskActions }

func (openSteer) Steer(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

func (openSteer) PersonWantsSlot(context.Context, domain.TaskID) (task.Outcome, error) {
	return task.Outcome{}, nil
}

// slotSteer counts the calls for a slot.
type slotSteer struct {
	openSteer
	wants *int
}

func (s slotSteer) PersonWantsSlot(context.Context, domain.TaskID) (task.Outcome, error) {
	*s.wants++
	return task.Outcome{}, nil
}

func askDeps(q *questions, terms Terminals) Deps {
	return Deps{
		TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Asks: q, Terms: terms, Act: openSteer{},
		Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Waiting}},
	}
}

func askServer(t *testing.T, d Deps) *httptest.Server {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, d)
	if err != nil {
		t.Fatal(err)
	}
	return deadlineServer(t, h)
}

// answerAs posts a person's answer to ask 1 of task 7, or a path after the ask, and reads the ask back.
func answerAs(t *testing.T, srv *httptest.Server, person, path, answer string) jsonAsk {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"answer": answer})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/tasks/7/asks/1/"+path, strings.NewReader(string(b)))
	req.Header.Set("X-User", person)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got jsonAsk
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil {
		t.Fatalf("%s answered %d %s", path, resp.StatusCode, body)
	}
	return got
}

func TestAnAnswerToATaskWithNoSlotIsKeptAndNotTyped(t *testing.T) {
	q, k := &questions{list: []domain.Ask{{ID: 1, Task: "7", Kind: domain.AskQuestion, Text: "Which?", Delivery: domain.AnswerDue}}}, &keyboard{}
	d := askDeps(q, k)
	d.Tasks = oneTask{t: domain.Task{ID: "7", State: domain.Waiting, Awaits: domain.AwaitsParked}}
	wants := 0
	d.Act = slotSteer{wants: &wants}
	srv := askServer(t, d)
	for i, path := range []string{"answer", "deliver"} {
		answerAs(t, srv, "ann", path, "yes")
		if got := q.at(0); len(k.typed()) != 0 || !got.Answered || got.Delivery != domain.AnswerDue || got.Undelivered != "" || wants != i+1 {
			t.Fatalf("%s typed %q, asked %d times for the slot and left ask %+v, want the answer due and the slot asked for", path, k.typed(), wants, got)
		}
		q.list[0].Delivery, q.list[0].Undelivered = domain.AnswerUndelivered, "the link moved"
	}
}

func TestTheAskToolKeepsOneAskForACallRepeatedWhileItIsOpen(t *testing.T) {
	q := &questions{}
	srv := askServer(t, askDeps(q, &keyboard{}))
	args := map[string]any{"question": "Which greeting?", "options": []string{"hello", "howdy"}}
	want := "Asked as ask 1. A person answers it on the task page; the answer arrives as a message that starts \"moor answer to ask 1:\". " +
		"End your turn to wait for it, or carry on with work that does not need it.\n"
	for range 2 {
		if text, isErr := callTool(t, srv, "ask", args); isErr || text != want {
			t.Fatalf("error %v, text %q", isErr, text)
		}
	}
	if len(q.list) != 1 || q.list[0].Text != "Which greeting?" || !slices.Equal(q.list[0].Options, []string{"hello", "howdy"}) ||
		q.list[0].Kind != domain.AskQuestion || q.list[0].Delivery != domain.AnswerDue {
		t.Errorf("asks %+v, want one question whose answer is typed", q.list)
	}
	if text, isErr := callTool(t, srv, "ask", map[string]any{"question": " "}); !isErr || !strings.Contains(text, "needs its question") {
		t.Errorf("an empty question: error %v, text %q", isErr, text)
	}
}

func TestTheSameQuestionAskedAgainAfterItsAnswerIsANewAsk(t *testing.T) {
	q := &questions{}
	srv := askServer(t, askDeps(q, &keyboard{}))
	args := map[string]any{"question": "Ship it?"}
	callTool(t, srv, "ask", args)
	answerAs(t, srv, "Mia", "answer", "not yet")
	if text, _ := callTool(t, srv, "ask", args); !strings.HasPrefix(text, "Asked as ask 2.") || len(q.list) != 2 || q.list[0].Key == q.list[1].Key {
		t.Errorf("asked again %q: asks %+v", text, q.list)
	}
}

func TestAnAnswerIsTypedAsOnePrefixedLineAndKeptAsDelivered(t *testing.T) {
	cases := map[string]struct{ answer, line string }{
		"one line":   {"howdy", "moor answer to ask 1: howdy"},
		"many lines": {"use howdy\r\nbecause\n\tthe README says so\x1b[2J", "moor answer to ask 1: use howdy ⏎ because ⏎  the README says so[2J"},
	}
	for name, c := range cases {
		q, k := &questions{}, &keyboard{}
		srv := askServer(t, askDeps(q, k))
		callTool(t, srv, "ask", map[string]any{"question": "Which greeting?"})
		got := answerAs(t, srv, "Mia", "answer", c.answer)
		if lines := k.typed(); !slices.Equal(lines, []string{c.line}) || got.Delivery != "delivered" || got.Answer != c.answer {
			t.Errorf("%s: typed %q, answer %+v", name, lines, got)
		}
	}
}

func TestAnAnswerTheTerminalRefusesIsKeptUndeliveredAndSentAgainByAPerson(t *testing.T) {
	q, k := &questions{}, &keyboard{err: domain.ErrRefused}
	srv := askServer(t, askDeps(q, k))
	callTool(t, srv, "ask", map[string]any{"question": "Which greeting?"})
	got := answerAs(t, srv, "Mia", "answer", "howdy")
	if got.Delivery != "failed" || got.Undelivered != "This task can no longer be typed to. Re-run to continue." || got.Answer != "howdy" || len(k.typed()) != 0 {
		t.Fatalf("answer %+v, typed %q", got, k.typed())
	}
	k.mu.Lock()
	k.err = nil
	k.mu.Unlock()
	if got := answerAs(t, srv, "Mia", "deliver", ""); got.Delivery != "delivered" || got.Undelivered != "" || !slices.Equal(k.typed(), []string{"moor answer to ask 1: howdy"}) {
		t.Errorf("sent again: %+v, typed %q", got, k.typed())
	}
}

func TestAnAskOfTheDeskRouteIsAnsweredWithoutTyping(t *testing.T) {
	q, k := &questions{list: []domain.Ask{{ID: 1, Task: "7", Key: "k", Kind: domain.AskQuestion, Text: "Which?"}}}, &keyboard{}
	srv := askServer(t, askDeps(q, k))
	if got := answerAs(t, srv, "Mia", "answer", "howdy"); got.Delivery != "" || len(k.typed()) != 0 {
		t.Errorf("answer %+v, typed %q", got, k.typed())
	}
}

// farTerms is a replica that does not hold task 7's link: holder does.
type farTerms struct {
	sessionless
	holder string
}

func (f farTerms) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return f.holder, false, nil
}

func TestAnAnswerReachesTheTerminalThroughTheReplicaThatHoldsIt(t *testing.T) {
	k := &keyboard{}
	holder := askServer(t, askDeps(&questions{}, k))
	q := &questions{}
	near := askServer(t, askDeps(q, farTerms{holder: holder.URL}))
	callTool(t, near, "ask", map[string]any{"question": "Which greeting?"})
	if got := answerAs(t, near, "Mia", "answer", "howdy"); got.Delivery != "delivered" || !slices.Equal(k.typed(), []string{"moor answer to ask 1: howdy"}) {
		t.Errorf("answer %+v, typed on the holder %q", got, k.typed())
	}
	gone := askServer(t, askDeps(q, farTerms{holder: "http://127.0.0.1:1"}))
	q.list[0].Delivery = domain.AnswerUndelivered
	if got := answerAs(t, gone, "Mia", "deliver", ""); got.Delivery != "failed" || !strings.Contains(got.Undelivered, "cannot reach it") {
		t.Errorf("through a replica that is gone: %+v", got)
	}
}

// An answer posted while the link's replica rolls fails, and a resend once the link is back types it once.
func TestAnAnswerPostedWhileTheLinksReplicaRollsIsSentAgainOnceTheLinkIsBack(t *testing.T) {
	q, k := &questions{}, &keyboard{}
	rolling := askServer(t, askDeps(q, farTerms{holder: "http://127.0.0.1:1"}))
	callTool(t, rolling, "ask", map[string]any{"question": "Which port?"})
	if got := answerAs(t, rolling, "Mia", "answer", "use port 8080"); got.Delivery != "failed" || !strings.Contains(got.Undelivered, "cannot reach it") {
		t.Fatalf("answer while the link's replica rolls: %+v", got)
	}
	relinked := askServer(t, askDeps(q, farTerms{holder: askServer(t, askDeps(&questions{}, k)).URL}))
	if got := answerAs(t, relinked, "Mia", "deliver", ""); got.Delivery != "delivered" || !slices.Equal(k.typed(), []string{"moor answer to ask 1: use port 8080"}) {
		t.Errorf("sent again once relinked: %+v, typed %q", got, k.typed())
	}
}

// An answer due while the runner restarts is kept undelivered as the runner reconnecting until a person resends it.
func TestAnAnswerDueWhileTheRunnerRestartsIsKeptUntilAPersonSendsItAgain(t *testing.T) {
	q, k := &questions{}, &keyboard{err: fmt.Errorf("terminal of 7: its machine is not linked: %w", domain.ErrNoSession)}
	srv := askServer(t, askDeps(q, k))
	callTool(t, srv, "ask", map[string]any{"question": "Which port?"})
	if got := answerAs(t, srv, "Mia", "answer", "use port 8080"); got.Delivery != "failed" || got.Undelivered != conversation.RunnerReconnecting {
		t.Fatalf("answer while the runner restarts: %+v", got)
	}
	k.mu.Lock()
	k.err = nil
	k.mu.Unlock()
	if got := answerAs(t, srv, "Mia", "deliver", ""); got.Delivery != "delivered" || !slices.Equal(k.typed(), []string{"moor answer to ask 1: use port 8080"}) {
		t.Errorf("sent again once the runner is back: %+v, typed %q", got, k.typed())
	}
}
