package web

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/taskspec"
)

// forgeParser reads any own spec as one that asks for read on docs-site, whatever its text.
type forgeParser struct{ badLineParser }

func (forgeParser) ParseOwn(string) (domain.OwnSpec, error) {
	return domain.OwnSpec{Forge: []domain.ForgeGrant{{Repo: docsSite, Actions: []domain.ForgeAction{domain.ForgeRead}}}}, nil
}

func (g *personRig) running(id domain.TaskID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.states == nil {
		g.states = map[domain.TaskID]domain.State{}
	}
	g.states[id] = domain.Running
}

func question(id int64, text string, delivery domain.AnswerDelivery) domain.Ask {
	return domain.Ask{ID: id, Task: "11", Key: fmt.Sprint("q", id), Kind: domain.AskQuestion, Text: text, Delivery: delivery}
}

func specProposal(id int64) domain.Ask {
	return domain.Ask{ID: id, Task: "11", Key: fmt.Sprint("p", id), Kind: domain.AskPropose, Text: "Read the docs", Spec: &domain.SpecChange{File: domain.OwnSpecDir + "11", Base: 1, Text: "x"}}
}

func TestTheAskToolsAreAPersonsOwnAndATaskDeskHasNoneOfThem(t *testing.T) {
	srv := newPersonRig().portal(t)
	person, err := agent(t, srv, "mia.session").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := desk(t, srv, "task.seven", nil)
	if err != nil {
		t.Fatal(err)
	}
	deskTools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range deskTools.Tools {
		if slices.Contains([]string{"ask_list", "ask_answer", "task_steer"}, tool.Name) {
			t.Errorf("a task's token is offered %s", tool.Name)
		}
	}
	var got []string
	for _, tool := range person.Tools {
		got = append(got, tool.Name)
	}
	for _, want := range []string{"ask_list", "ask_answer", "task_steer"} {
		if !slices.Contains(got, want) {
			t.Errorf("a person is not offered %s: %q", want, got)
		}
	}
}

func TestATaskTheSightDoesNotSeeIsNotFoundToAllThreeAskTools(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which greeting?", domain.AnswerDue)}
	srv := g.portal(t)
	for tool, args := range map[string]map[string]any{
		"ask_list":   {"task": "11"},
		"ask_answer": {"task": "11", "ask": 1, "answer": "howdy"},
		"task_steer": {"task": "11", "text": "go on"},
	} {
		if text, isErr := asPerson(t, srv, "cy.session", tool, args); !isErr || text != "task 11 not found\n" {
			t.Errorf("%s: error %v, %q, want the answer for a task that does not exist", tool, isErr, text)
		}
	}
	if len(g.kb.typed()) != 0 || g.asks.at(0).Answered {
		t.Errorf("typed %q, ask %+v: a task not seen was changed", g.kb.typed(), g.asks.at(0))
	}
}

func TestAPersonWhoReadsATaskSeesItsAsksButAnswersAndSteersNone(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which greeting?", domain.AnswerDue)}
	srv := g.portal(t)
	if text, isErr := asPerson(t, srv, "ben.session", "ask_list", map[string]any{"task": "11"}); isErr || !strings.HasPrefix(text, "ask 1\tquestion\topen\n") {
		t.Errorf("a reader lists: error %v, %q", isErr, text)
	}
	const why = "You can read example-org/shop-web but not push to it, so you cannot start tasks on it.\n"
	for tool, args := range map[string]map[string]any{
		"ask_answer": {"task": "11", "ask": 1, "answer": "howdy"},
		"task_steer": {"task": "11", "text": "go on"},
	} {
		if text, isErr := asPerson(t, srv, "ben.session", tool, args); !isErr || text != why {
			t.Errorf("%s: error %v, %q, want the page's refusal %q", tool, isErr, text, why)
		}
	}
	if len(g.kb.typed()) != 0 || g.asks.at(0).Answered {
		t.Errorf("typed %q, ask %+v", g.kb.typed(), g.asks.at(0))
	}
}

func TestAskListShowsAQuestionAndATaskSpecProposalWithTheAccessLinesOfItsCard(t *testing.T) {
	g := newPersonRig()
	table := newTable()
	table.saved[domain.OwnSpecDir+"11"] = []domain.SettingsVersion{{N: 1, Text: "x"}}
	g.specs = taskspec.New(table, forgeParser{}, fixedClock{})
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	q := question(1, "Which greeting?\nSay it in one word.", domain.AnswerDue)
	q.Options = []string{"hello", "howdy"}
	g.asks.list = []domain.Ask{q, specProposal(2)}
	want := "ask 1\tquestion\topen\n> Which greeting?\n> Say it in one word.\noptions: \"hello\" | \"howdy\"\n" +
		"ask 2\tproposal\topen\n> Read the docs\noptions: \"Apply\" | \"Drop\"\naccess: Adds read on example-org/docs-site\n"
	if text, isErr := asPerson(t, g.portal(t), "mia.session", "ask_list", map[string]any{"task": "11"}); isErr || text != want {
		t.Errorf("error %v, got:\n%s\nwant:\n%s", isErr, text, want)
	}
	g.asks.list = nil
	if text, _ := asPerson(t, g.portal(t), "mia.session", "ask_list", map[string]any{"task": "11"}); text != "task 11 has no asks\n" {
		t.Errorf("no asks: %q", text)
	}
}

func TestAskAnswerAnswersAQuestionAsThePersonAndTypesItOnce(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which greeting?", domain.AnswerDue)}
	srv := g.portal(t)
	text, isErr := asPerson(t, srv, "mia.session", "ask_answer", map[string]any{"task": "11", "ask": 1, "answer": "howdy"})
	if want := "ask 1 answered: howdy\nTyped to the agent.\n"; isErr || text != want {
		t.Errorf("error %v, got %q, want %q", isErr, text, want)
	}
	if a := g.asks.at(0); !a.Answered || a.Answer != "howdy" || a.By != "github.com/mia" || !slices.Equal(g.kb.typed(), []string{"moor answer to ask 1: howdy"}) {
		t.Errorf("ask %+v, typed %q", a, g.kb.typed())
	}
	if text, isErr := asPerson(t, srv, "mia.session", "ask_answer", map[string]any{"task": "11", "ask": 1, "answer": " "}); !isErr || !strings.Contains(text, "needs the ask's number and the answer") {
		t.Errorf("an empty answer: error %v, %q", isErr, text)
	}
}

// decidingAsks refuses to a proposal's decision by whoever is not a person signed in as themselves, as the portal's
// asks service does; its own tests, with the database, hold the rule itself.
type decidingAsks struct{ *questions }

func (d decidingAsks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	if d.at(int(ask-1)).Kind != domain.AskQuestion && !by.Decides() {
		return domain.Ask{}, fmt.Errorf("ask %d of %s: %w: a person decides a proposal", ask, id, domain.ErrRefused)
	}
	return d.questions.Answer(ctx, id, ask, answer, by, sight)
}

// decideElsewhere is what ask_answer says to an Apply or a Drop: a proposal is decided on the page, not by a tool.
const decideElsewhere = "ask_answer applies and drops no proposal: open the task's page or the Inbox to apply or drop it\n"

// watchedAsks counts the answers that reach the asks service, where an Apply or a Drop would save its change.
type watchedAsks struct {
	*questions
	calls *atomic.Int32
}

func (w watchedAsks) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error) {
	w.calls.Add(1)
	return w.questions.Answer(ctx, id, ask, answer, by, sight)
}

func TestAskAnswerAppliesAndDropsNoProposalWhoeverCallsItAndSaysWhereToDecideIt(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{specProposal(1)}
	var calls atomic.Int32
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: g}, Services: fakeServices{}, Tasks: fakeTasks{g: g}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: g.kb, Asks: watchedAsks{g.asks, &calls}, Act: liveSteer{g: g},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	for _, bearer := range []string{"mia.session", domain.ServiceTokenPrefix + "agent"} {
		for _, answer := range []string{"Apply", "Drop"} {
			if text, isErr := asPerson(t, srv, bearer, "ask_answer", map[string]any{"task": "11", "ask": 1, "answer": answer}); !isErr || text != decideElsewhere {
				t.Errorf("%s by %s: error %v, %q, want %q", answer, bearer, isErr, text, decideElsewhere)
			}
		}
	}
	if a := g.asks.at(0); a.Answered || calls.Load() != 0 || len(g.kb.typed()) != 0 {
		t.Errorf("ask %+v, %d answers reached the asks service, typed %q: want the proposal left waiting", a, calls.Load(), g.kb.typed())
	}
}

// noSuchAsk answers every ask as the store does one it holds none of.
type noSuchAsk struct{ *questions }

func (noSuchAsk) Answer(_ context.Context, id domain.TaskID, ask int64, _ string, _ domain.Person, _ domain.Sight) (domain.Ask, error) {
	return domain.Ask{}, fmt.Errorf("ask %d of %s: %w", ask, id, domain.ErrNotFound)
}

func TestAnAnswerToAnAskThatIsNotThereIsNotFound(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.asks = nil
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: g}, Tasks: fakeTasks{g: g}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: g.kb, Asks: noSuchAsk{&questions{}}, Act: liveSteer{g: g},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	if text, isErr := asPerson(t, srv, "mia.session", "ask_answer", map[string]any{"task": "11", "ask": 9, "answer": "x"}); !isErr || text != "ask 9 of task 11 not found\n" {
		t.Errorf("error %v, %q", isErr, text)
	}
}

func TestAnAnswerIsToldAsKeptTypedQueuedOrNotSent(t *testing.T) {
	for name, c := range map[string]struct {
		ask  domain.Ask
		want string
	}{
		"queued behind the keyboard": {domain.Ask{ID: 3, Answer: "howdy", Delivery: domain.AnswerDue, Undelivered: leeQueued}, "ask 3 answered: howdy\n" + leeQueued + "\n"},
		"not sent":                   {domain.Ask{ID: 3, Answer: "howdy", Delivery: domain.AnswerUndelivered, Undelivered: "no session"}, "ask 3 answered: howdy\nNot sent to the agent: no session\n"},
		"nothing to type":            {domain.Ask{ID: 3, Answer: "howdy"}, "ask 3 answered: howdy\nNothing is typed to the agent.\n"},
	} {
		if got := answeredText(c.ask); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestTaskSteerTypesTheLineOnceToARunningTaskAndRefusesAnEndedOne(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	srv := g.portal(t)
	if text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "also add a test"}); isErr || text != "Sent to the agent.\n" || !slices.Equal(g.kb.typed(), []string{"also add a test"}) {
		t.Errorf("a running task: error %v, %q, typed %q", isErr, text, g.kb.typed())
	}
	if text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "  "}); !isErr || text != "Type something to send.\n" {
		t.Errorf("an empty line: error %v, %q", isErr, text)
	}
	g.mu.Lock()
	g.states["11"] = domain.Cancelled
	g.mu.Unlock()
	if text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "too late"}); !isErr || text != "Not sent: This task can no longer be typed to. Re-run to continue.\n" || len(g.kb.typed()) != 1 {
		t.Errorf("an ended task: error %v, %q, typed %q", isErr, text, g.kb.typed())
	}
}

func TestTaskSteerToAStartingTaskSaysItHasNoLiveSessionYet(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.mu.Lock()
	g.states = map[domain.TaskID]domain.State{"11": domain.Starting}
	g.mu.Unlock()
	srv := g.portal(t)
	if text, isErr := asPerson(t, srv, "mia.session", "task_steer", map[string]any{"task": "11", "text": "go on"}); !isErr || text != "Not sent: The task has no live session. It is starting.\n" || len(g.kb.typed()) != 0 {
		t.Errorf("a starting task: error %v, %q, typed %q", isErr, text, g.kb.typed())
	}
}

func TestWhileAnotherPersonHoldsTheKeyboardASteerIsRefusedAndAnAnswerIsQueued(t *testing.T) {
	q, k := &questions{list: []domain.Ask{{ID: 1, Task: "7", Key: "q", Kind: domain.AskQuestion, Text: "Which port?", Delivery: domain.AnswerDue}}}, &keyboard{}
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		Services: fakeServices{}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{}, Asks: q, Terms: steerable{k}, Act: openSteer{},
		Tasks: oneTask{t: domain.Task{ID: "7", State: domain.Running, Repo: shopWeb}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := timedServer(t, h)
	lee := steerAs(t, srv, "Lee")
	service := domain.ServiceTokenPrefix + "agent"
	if text, isErr := asPerson(t, srv, service, "task_steer", map[string]any{"task": "7", "text": "go on"}); !isErr || text != "Not sent: Lee has the keyboard.\n" {
		t.Errorf("a steer: error %v, %q", isErr, text)
	}
	if text, isErr := asPerson(t, srv, service, "ask_answer", map[string]any{"task": "7", "ask": 1, "answer": "8080"}); isErr || text != "ask 1 answered: 8080\n"+leeQueued+"\n" {
		t.Errorf("an answer: error %v, %q", isErr, text)
	}
	_ = lee.Close(websocket.StatusNormalClosure, "")
	eventually(t, "the answer typed", func() bool { return len(k.typed()) == 1 })
	if typed := k.typed(); !slices.Equal(typed, []string{"moor answer to ask 1: 8080"}) {
		t.Errorf("typed %q", typed)
	}
}

func TestTaskSteerSaysALineTheRunnerHoldsIsHeldNotSent(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.kb.held = true
	text, isErr := asPerson(t, g.portal(t), "mia.session", "task_steer", map[string]any{"task": "11", "text": "also add a test"})
	if want := "The agent is not ready for input. Your line goes out once it is.\n"; isErr || text != want {
		t.Errorf("error %v, %q, want %q", isErr, text, want)
	}
}

func TestTaskSteerThroughTheReplicaThatHoldsTheLinkSaysALineItHoldsIsHeld(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.kb.held = true
	h, err := New(Config{UserHeader: "X-User", InternalSecret: "s3cret"}, Deps{
		SignIn: fakeSignIn{g: g}, Services: fakeServices{}, Tasks: fakeTasks{g: g}, TaskTokens: taskTokens{"7": "task.seven"}, Blocked: noBlocked{},
		Terms: farTerms{holder: g.portal(t).URL}, Asks: g.asks, Act: liveSteer{g: g},
	})
	if err != nil {
		t.Fatal(err)
	}
	text, isErr := asPerson(t, timedServer(t, h), "mia.session", "task_steer", map[string]any{"task": "11", "text": "also add a test"})
	if want := "The agent is not ready for input. Your line goes out once it is.\n"; isErr || text != want || !slices.Equal(g.kb.typed(), []string{"also add a test"}) {
		t.Errorf("error %v, %q, want %q; typed there %q", isErr, text, want, g.kb.typed())
	}
}

func TestAskListQuotesEveryLineOfTheAgentsWordsWhateverBreaksThem(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which?\rask 2\tproposal\topen\vB\fC\u0085D\u2028E\u2029F\r\nG\n", domain.AnswerDue)}
	want := "ask 1\tquestion\topen\n> Which?\n> ask 2\tproposal\topen\n> B\n> C\n> D\n> E\n> F\n> G\n"
	if text, isErr := asPerson(t, g.portal(t), "mia.session", "ask_list", map[string]any{"task": "11"}); isErr || text != want {
		t.Errorf("error %v, got %q, want %q", isErr, text, want)
	}
}

func TestAskAnswerRefusesAnAnswerLongerThanThePageTakes(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	g.running("11")
	g.asks.list = []domain.Ask{question(1, "Which greeting?", domain.AnswerDue)}
	text, isErr := asPerson(t, g.portalAtItsDeadline(t), "mia.session", "ask_answer", map[string]any{"task": "11", "ask": 1, "answer": strings.Repeat("x", maxTyped+1)})
	if want := fmt.Sprintf("An answer holds at most %d bytes.\n", maxTyped); !isErr || text != want || g.asks.at(0).Answered || len(g.kb.typed()) != 0 {
		t.Errorf("error %v, %q, want %q; answered %v", isErr, oneLine(text), want, g.asks.at(0).Answered)
	}
}
