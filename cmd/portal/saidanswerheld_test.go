package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// heldCase brings a rig's task, which waits on one question, to a state that takes no answer while the question stays
// open, the way a person's thread brings it there.
type heldCase struct {
	name  string
	state domain.State
	to    func(g *answerRig)
}

var heldCases = []heldCase{
	{"reopened after its session ended", domain.Queued, func(g *answerRig) { g.fail(); g.reopen() }},
	{"starting again after its session ended", domain.Starting, func(g *answerRig) {
		g.fail()
		g.reopen()
		g.report(task.Report{Kind: task.SlotTaken, Runner: "r1"})
	}},
	{"reopened after its question expired", domain.Queued, func(g *answerRig) { g.expire(); g.reopen() }},
}

// reopen has Kai say "go on" in the thread of the ended task, which starts it again.
func (g *answerRig) reopen() {
	g.t.Helper()
	delivery := g.say(g.p, slackKai, "go on")
	if out, want := g.p.outcome(g.t, delivery), "passed to task "+string(g.task)+", which starts again"; out != want {
		g.t.Fatalf("outcome %q, want %q", out, want)
	}
}

func (g *answerRig) report(rep task.Report) {
	g.t.Helper()
	if _, err := g.p.tasks.Report(context.Background(), g.task, rep); err != nil {
		g.t.Fatal(err)
	}
}

// fail ends the task's session while it waits: the task fails with its question open.
func (g *answerRig) fail() {
	g.t.Helper()
	g.report(task.Report{Kind: task.PartLost, Run: 1, Runner: "r1", Text: "the agent's Box is gone"})
	if s := g.state(); s != domain.Failed {
		g.t.Fatalf("the task is %s, want failed", s)
	}
	g.clock.Advance(slackCfg.KeepWindow + time.Second)
}

// expire ends the task as its question running out does. A thread's question has no expiry of its own, which only an
// ask of a task an event started has, so the row is set as that expiry leaves it, its Boxes gone.
func (g *answerRig) expire() {
	g.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, g.dsn)
	if err != nil {
		g.t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	now := g.clock.Now()
	if _, err := conn.Exec(ctx, "UPDATE tasks SET state = 'unanswered', ended_at = $1, keep_until = $2 WHERE id = $3", now, now.Add(-time.Second), string(g.task)); err != nil {
		g.t.Fatal(err)
	}
	if s := g.state(); s != domain.Unanswered {
		g.t.Fatalf("the task is %s, want unanswered", s)
	}
}

// heldLine is what became of "use staging" said in the thread: the delivery's outcome, the lines handed to the session,
// the asks and what the agent was typed.
type heldLine struct {
	outcome string
	handed  []string
	open    bool
	typed   []string
}

// sayHeld brings a fresh rig to c with the answer road wired or, as on develop, not, and has Kai say "use staging".
func sayHeld(t *testing.T, c heldCase, wired bool) heldLine {
	t.Helper()
	g := newAnswerRig(t)
	if !wired {
		g.p.events.Answering(nil)
	}
	g.question("Which environment?")
	c.to(g)
	if s := g.state(); s != c.state {
		t.Fatalf("the task is %s, want %s", s, c.state)
	}
	delivery := g.say(g.p, slackKai, "use staging")
	asks := g.asksNow()
	out := heldLine{outcome: g.p.outcome(t, delivery), handed: g.hands.all(), typed: g.typist.typed()}
	out.open = len(asks) == 1 && asks[0].Open()
	if want := "passed to task " + string(g.task); out.outcome != want {
		t.Errorf("wired %v: outcome %q, want %q", wired, out.outcome, want)
	}
	return out
}

// A line to a task whose state takes no answer is held for the start exactly as develop holds it, though one question is
// open: the answer road would refuse it, and a line it refuses must not be lost.
func TestALineToATaskThatTakesNoAnswerIsHeldAsOnDevelop(t *testing.T) {
	t.Parallel()
	for _, c := range heldCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, develop := sayHeld(t, c, true), sayHeld(t, c, false)
			if !slices.Equal(got.handed, develop.handed) || got.open != develop.open || !slices.Equal(got.typed, develop.typed) {
				t.Errorf("wired %+v, want as on develop %+v", got, develop)
			}
			if !slices.Equal(got.handed, []string{"go on", "use staging"}) || !got.open || len(got.typed) != 0 {
				t.Errorf("%+v, want the line handed once after the reopening line, the question open and nothing typed", got)
			}
		})
	}
}

// A line whose question a dead decider claims waits out the claim pass by pass, spends none of its tries meanwhile and
// holds no pass: a later thread's line is read in the same pass. Once the claim cannot be the reason any more, the line
// is steered once, as on develop.
func TestALineWhoseQuestionADeadDeciderClaimsWaitsThenSteersOnce(t *testing.T) {
	t.Parallel()
	g := newAnswerRig(t)
	ask := g.question("Which environment?")
	if _, held, err := g.p.db.ClaimDecision(context.Background(), g.task, ask.ID, decideLease); err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}
	line := g.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: "use staging", ThreadTS: g.root.TS})
	other := g.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: slackLine})
	g.posted += 2
	g.waitAcks(1 + g.posted)
	began := time.Now()
	g.p.pass()
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the pass took %s, want it never held by the claimed line", took)
	}
	if out := g.p.outcome(t, other.EventID); out == domain.UnreadDelivery {
		t.Errorf("the later thread's line is %q, want it read in the pass the claimed line waited in", out)
	}
	g.waitsOnClaim(line.EventID, 70*time.Second)
	g.clock.Advance(30 * time.Second)
	g.p.pass()
	g.p.pass()
	if out := g.p.outcome(t, line.EventID); out != "passed to task "+string(g.task) {
		t.Errorf("outcome %q, want the line steered as on develop", out)
	}
	if h := g.hands.all(); !slices.Equal(h, []string{"use staging"}) || len(g.typist.typed()) != 0 {
		t.Errorf("handed %q, typed %q; want the line steered once and no answer typed", h, g.typist.typed())
	}
}

// waitsOnClaim fails unless the delivery stays unread, with no try spent and nothing handed, over the passes of a 5 s
// reader until upTo after it was kept.
func (g *answerRig) waitsOnClaim(delivery string, upTo time.Duration) {
	g.t.Helper()
	for waited := time.Duration(0); waited <= upTo; waited += slackReadEvery {
		if out, tries := g.p.outcome(g.t, delivery), g.tries(delivery); out != domain.UnreadDelivery || tries != 0 || len(g.hands.all()) != 0 {
			g.t.Fatalf("after %s: outcome %q, %d tries, handed %q; want it waiting on the claim with no try spent", waited, out, tries, g.hands.all())
		}
		g.clock.Advance(slackReadEvery)
		g.p.pass()
	}
}

func (g *answerRig) tries(delivery string) int {
	g.t.Helper()
	return g.count("SELECT tries FROM inbound_events WHERE delivery_id = '" + delivery + "'")
}
