package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
)

const meiPerson = domain.Person("mei@example.com")

// typist is the session of a task: it keeps each line the answer route types into it.
type typist struct {
	web.Terminals
	mu    sync.Mutex
	lines []string
}

func (t *typist) TermHolder(context.Context, domain.TaskID) (string, bool, error) {
	return "", true, nil
}

func (t *typist) Type(_ context.Context, _ domain.TaskID, text, _ string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, text)
	return "", nil
}

func (t *typist) TypeHeld(ctx context.Context, id domain.TaskID, text, line string) (string, error) {
	return t.Type(ctx, id, text, line)
}

func (t *typist) typed() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.lines)
}

// handed keeps each line the inbound service hands a task's session as a steer.
type handed struct {
	mu    sync.Mutex
	lines []string
}

func (h *handed) HandHeld(_ context.Context, _ domain.TaskID, d domain.MessageData) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, d.Text)
}

func (h *handed) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.lines)
}

// answerRig is a Slack thread whose task a replica started, with the portal's answer route behind its inbound service.
type answerRig struct {
	*slackRig
	p      *slackReplica
	hands  *handed
	typist *typist
	root   slacktest.Sent
	task   domain.TaskID
	posted int
}

// road is the said line's road to the portal's answer route over replica p's store.
func (g *answerRig) road(p *slackReplica) saidAnswers { return saidAnswers{g.decider(p)} }

// decider is the portal's answer route over replica p's store, typing into the rig's one session.
func (g *answerRig) decider(p *slackReplica) *web.Decider {
	key, err := base64.StdEncoding.DecodeString(testKeyB64)
	if err != nil {
		g.t.Fatal(err)
	}
	asks := newAsks(config{secretKey: key}, p.db, p.tasks, nil, nil, nil)
	deps := web.Deps{Asks: asks, Tasks: p.db, Act: acts{Service: p.tasks}, Messages: p.tasks, Terms: g.typist}
	return web.NewDecider(web.Config{}, deps)
}

// newAnswerRig starts a task from Kai's mention in #shop and has it running.
func newAnswerRig(t *testing.T) *answerRig {
	t.Helper()
	return newAnswerRigOn(t, 0)
}

// newAnswerRigOn is newAnswerRig with each replica's pool capped at conns, 0 for the store's default.
func newAnswerRigOn(t *testing.T, conns int32) *answerRig {
	t.Helper()
	r := newSlackRig(t)
	r.conns = conns
	g := &answerRig{slackRig: r, hands: &handed{}, typist: &typist{}}
	r.hands = g.hands
	g.p = r.replica(nil)
	g.p.events.Answering(g.road(g.p))
	g.p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	g.root = r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	g.p.pass()
	th, found := g.p.thread(t, shopChan+"/"+g.root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want a task started on it", th, found)
	}
	g.task = th.Task
	ctx := context.Background()
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "r1"}, {Kind: task.PartsUp, Run: 1, Runner: "r1"}} {
		if _, err := g.p.tasks.Report(ctx, g.task, rep); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// asks adds an ask of the task as the ask tool and the propose tool do, and has the task wait on it.
func (g *answerRig) question(text string) domain.Ask {
	g.t.Helper()
	return g.add(domain.Ask{Task: g.task, Key: "q-" + text, Kind: domain.AskQuestion, Text: text, Delivery: domain.AnswerDue})
}

func (g *answerRig) proposal() domain.Ask {
	g.t.Helper()
	return g.add(domain.Ask{Task: g.task, Key: "p-1", Kind: domain.AskPropose, Text: "Change the settings", Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 1, Text: "a: 1\n"}})
}

func (g *answerRig) add(in domain.Ask) domain.Ask {
	g.t.Helper()
	ctx := context.Background()
	got, err := g.p.db.AddAsk(ctx, in)
	if err != nil {
		g.t.Fatal(err)
	}
	if _, err := g.p.tasks.RecordAsk(ctx, g.task, domain.AskDataOf(got, domain.AskCreated)); err != nil {
		g.t.Fatal(err)
	}
	if got.Kind == domain.AskQuestion {
		if _, err := g.p.tasks.Asked(ctx, g.task); err != nil {
			g.t.Fatal(err)
		}
	}
	return got
}

// say has who write text in the task's thread and replica p read it.
func (g *answerRig) say(p *slackReplica, who, text string) string {
	g.t.Helper()
	sent := g.mention(slacktest.Mention{Channel: shopChan, User: who, Text: text, ThreadTS: g.root.TS})
	g.posted++
	g.waitAcks(1 + g.posted)
	p.pass()
	return sent.EventID
}

func (g *answerRig) asksNow() []domain.Ask {
	g.t.Helper()
	list, err := g.p.db.Asks(context.Background(), g.task)
	if err != nil {
		g.t.Fatal(err)
	}
	return list
}

func (g *answerRig) state() domain.State {
	g.t.Helper()
	got, err := g.p.db.Load(context.Background(), g.task)
	if err != nil {
		g.t.Fatal(err)
	}
	return got.State
}

// messages are the lines of people the task's conversation keeps as rows, which a steer adds and an answer does not.
func (g *answerRig) messages(text string) int {
	g.t.Helper()
	rows, err := g.p.db.EventsAfter(context.Background(), g.task, 0, 1000)
	if err != nil {
		g.t.Fatal(err)
	}
	n := 0
	for _, row := range rows {
		var d domain.MessageData
		if row.Kind == domain.KindMessage && json.Unmarshal(row.Data, &d) == nil && d.Text == text {
			n++
		}
	}
	return n
}

func TestALineInTheThreadOfAWaitingTaskAnswersItsOneQuestion(t *testing.T) {
	t.Parallel()
	t.Run("the starter", func(t *testing.T) {
		t.Parallel()
		answersTheQuestion(t, slackKai, kaiPerson)
	})
	t.Run("another member", func(t *testing.T) {
		t.Parallel()
		answersTheQuestion(t, slackMei, meiPerson)
	})
}

// answersTheQuestion has user say "use staging" in the thread of a task that waits on one question, and checks that the
// question is answered by person, the task runs, and the agent is typed the answer once and no steer.
func answersTheQuestion(t *testing.T, user string, person domain.Person) {
	t.Helper()
	g := newAnswerRig(t)
	ask := g.question("Which environment?")
	if s := g.state(); s != domain.Waiting {
		t.Fatalf("the task is %s, want waiting on the question", s)
	}
	delivery := g.say(g.p, user, "use staging")
	got := g.asksNow()
	if len(got) != 1 || !got[0].Answered || got[0].Answer != "use staging" || got[0].By != person {
		t.Fatalf("asks %+v, want the question answered \"use staging\" by %s", got, person)
	}
	if s := g.state(); s != domain.Running {
		t.Errorf("the task is %s, want running again", s)
	}
	if want := []string{domain.AnswerPrefix(ask.ID) + " use staging"}; !slices.Equal(g.typist.typed(), want) {
		t.Errorf("the agent was typed %q, want the answer once: %q", g.typist.typed(), want)
	}
	if h := g.hands.all(); len(h) != 0 || g.messages("use staging") != 0 {
		t.Errorf("the line was also a steer: handed %q, %d rows", h, g.messages("use staging"))
	}
	if out := g.p.outcome(t, delivery); out != fmt.Sprintf("answered ask %d of task %s", ask.ID, g.task) {
		t.Errorf("outcome %q", out)
	}
}

func TestAnOpenProposalBesideTheQuestionStaysOpenAndTheQuestionTakesTheLine(t *testing.T) {
	t.Parallel()
	g := newAnswerRig(t)
	prop := g.proposal()
	ask := g.question("Which environment?")
	g.say(g.p, slackKai, "use staging")
	byID := map[int64]domain.Ask{}
	for _, a := range g.asksNow() {
		byID[a.ID] = a
	}
	if q := byID[ask.ID]; !q.Answered || q.Answer != "use staging" {
		t.Errorf("the question %+v, want it answered", q)
	}
	if p := byID[prop.ID]; p.Answered || !p.Open() {
		t.Errorf("the proposal %+v, want it open: words never decide it", p)
	}
	if len(g.hands.all()) != 0 {
		t.Errorf("handed %q, want no steer", g.hands.all())
	}
}

func TestTwoOpenQuestionsOrOnlyAProposalLeaveTheLineASteer(t *testing.T) {
	t.Parallel()
	cases := map[string]func(g *answerRig){
		"two questions":   func(g *answerRig) { g.question("Which environment?"); g.question("Which port?") },
		"only a proposal": func(g *answerRig) { g.proposal() },
		"no ask":          func(g *answerRig) {},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newAnswerRig(t)
			setup(g)
			g.wantSteer(g.say(g.p, slackKai, "use staging"))
		})
	}
}

// wantSteer fails unless the delivery's line went to the task once as a steer, as it does without the rule, and no ask
// was answered.
func (g *answerRig) wantSteer(delivery string) {
	g.t.Helper()
	for _, a := range g.asksNow() {
		if a.Answered {
			g.t.Errorf("ask %+v answered, want none", a)
		}
	}
	if h := g.hands.all(); !slices.Equal(h, []string{"use staging"}) {
		g.t.Errorf("handed %q, want the line once as a steer", h)
	}
	if out := g.p.outcome(g.t, delivery); out != "passed to task "+string(g.task) {
		g.t.Errorf("outcome %q, want it passed as today", out)
	}
}

func TestALineWithNoWordsAfterTheMentionDoesNotAnswer(t *testing.T) {
	t.Parallel()
	g := newAnswerRig(t)
	g.question("Which environment?")
	g.say(g.p, slackKai, "")
	if got := g.asksNow(); len(got) != 1 || got[0].Answered {
		t.Errorf("asks %+v, want the question still open", got)
	}
	if typed := g.typist.typed(); len(typed) != 0 {
		t.Errorf("typed %q, want nothing", typed)
	}
}

// portalMode is how the portal's own answer meets the said line's, which the portalGate orders.
type portalMode int

const (
	portalFirst portalMode = iota
	slackFirst
	together
)

// portalGate stands in the said line's road: it has the portal answer the same question with its own words, before, after or
// during the said line's answer, once, whichever replica reaches it first.
type portalGate struct {
	inner  inbound.Answers
	portal func()
	mode   portalMode
	once   *sync.Once
}

func (g *portalGate) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, line string) error {
	switch g.mode {
	case portalFirst:
		g.once.Do(g.portal)
		return g.inner.Answer(ctx, id, ask, answer, by, line) //nolint:wrapcheck // the road names the ask
	case slackFirst:
		err := g.inner.Answer(ctx, id, ask, answer, by, line)
		g.once.Do(g.portal)
		return err //nolint:wrapcheck // the road names the ask
	case together:
	}
	var wg sync.WaitGroup
	wg.Go(func() { g.once.Do(g.portal) })
	err := g.inner.Answer(ctx, id, ask, answer, by, line)
	wg.Wait()
	return err //nolint:wrapcheck // the road names the ask
}

func TestThePortalAnsweringAtTheSameInstantLeavesOneAnswerAndTheSlackWordsOnce(t *testing.T) {
	t.Parallel()
	for i := range 20 {
		mode := portalMode(i % 3)
		t.Run(fmt.Sprintf("run %d mode %d", i, mode), func(t *testing.T) {
			t.Parallel()
			g := newAnswerRig(t)
			ask := g.question("Which environment?")
			portalErr := g.race(ask, mode)
			g.wantOneAnswerAndTheWordsOnce(ask, portalErr)
		})
	}
}

// race has the same line, "use staging", routed by two replicas that read it at once, and the portal answer "use prod" as
// mode orders against it. It gives the error the portal's answer got.
func (g *answerRig) race(ask domain.Ask, mode portalMode) error {
	var portalErr error
	portal := func() {
		_, portalErr = g.decider(g.p).Answer(context.Background(), g.task, ask.ID, "use prod", meiPerson, domain.Sight{})
	}
	at, once := newRace("reclaim"), &sync.Once{}
	a, b := g.replica(at.side("", true)), g.replica(at.side("", false))
	a.events.Answering(&portalGate{inner: g.road(a), portal: portal, mode: mode, once: once})
	b.events.Answering(&portalGate{inner: g.road(b), portal: portal, mode: mode, once: once})
	g.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: "use staging", ThreadTS: g.root.TS})
	g.waitAcks(2)
	both(a, b)
	// A line that met the portal's claim waits for the next pass, which the reader's ticker runs.
	g.p.pass()
	return portalErr //nolint:wrapcheck // the test reads the route's own error
}

// wantOneAnswerAndTheWordsOnce fails unless one answer was kept and typed once, and the Slack words reached the agent
// once, as that answer or as a steer, and never both.
func (g *answerRig) wantOneAnswerAndTheWordsOnce(ask domain.Ask, portalErr error) {
	g.t.Helper()
	list := g.asksNow()
	if len(list) != 1 || !list[0].Answered {
		g.t.Fatalf("asks %+v, want the question answered once", list)
	}
	answer, steers := list[0].Answer, g.hands.all()
	want := map[string][]string{"use staging": nil, "use prod": {"use staging"}}
	wantSteers, ok := want[answer]
	if !ok {
		g.t.Fatalf("answer %q, want one of the two", answer)
	}
	if typed, wantTyped := g.typist.typed(), []string{domain.AnswerPrefix(ask.ID) + " " + answer}; !slices.Equal(typed, wantTyped) {
		g.t.Errorf("typed %q, want the one answer %q: never two answers", typed, wantTyped)
	}
	if !slices.Equal(steers, wantSteers) {
		g.t.Errorf("answer %q with steers %q, want the Slack words once: as the answer or, when the portal answered first, as one steer", answer, steers)
	}
	if (answer == "use staging") != (portalErr != nil) {
		g.t.Errorf("the portal's answer to a question taken by %q: %v", answer, portalErr)
	}
}
