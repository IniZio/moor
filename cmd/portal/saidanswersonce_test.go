package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

// errTyping is a failure after the road stored the answer, as typing it to the agent fails.
var errTyping = errors.New("typing failed")

// diesAt is a said line's road on a replica that dies once: before it reaches the portal's road, or after that road
// stored the answer and before the line's route went on. Each later call is the road's own.
type diesAt struct {
	inbound.Answers
	after bool
	once  sync.Once
}

func (d *diesAt) Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, line string) error {
	died := false
	d.once.Do(func() { died = true })
	switch {
	case !died:
	case d.after:
		if err := d.Answers.Answer(ctx, id, ask, answer, by, line); err != nil {
			return err //nolint:wrapcheck // the road names the ask
		}
		return errTyping
	default:
		return errTyping
	}
	return d.Answers.Answer(ctx, id, ask, answer, by, line) //nolint:wrapcheck // the road names the ask
}

// wantAnsweredOnce fails unless the delivery answered ask with "use staging" and the agent was typed that answer once,
// with no steer.
func (g *answerRig) wantAnsweredOnce(ask domain.Ask, delivery string) {
	g.t.Helper()
	got := g.asksNow()
	if len(got) != 1 || !got[0].Answered || got[0].Answer != "use staging" {
		g.t.Errorf("asks %+v, want the question answered \"use staging\"", got)
	}
	if want := []string{domain.AnswerPrefix(ask.ID) + " use staging"}; !slices.Equal(g.typist.typed(), want) {
		g.t.Errorf("the agent was typed %q, want the answer once: %q", g.typist.typed(), want)
	}
	if h := g.hands.all(); len(h) != 0 || g.messages("use staging") != 0 {
		g.t.Errorf("the line was also a steer: handed %q, %d rows", h, g.messages("use staging"))
	}
	if out := g.p.outcome(g.t, delivery); out != fmt.Sprintf("answered ask %d of task %s", ask.ID, g.task) {
		g.t.Errorf("outcome %q, want the line answered", out)
	}
}

func TestARoadThatFailsAfterItStoredTheAnswerTypesTheWordsOnceAcrossTheRetryPass(t *testing.T) {
	t.Parallel()
	g := newAnswerRig(t)
	g.p.events.Answering(&diesAt{Answers: g.road(g.p), after: true})
	ask := g.question("Which environment?")
	delivery := g.say(g.p, slackKai, "use staging")
	g.p.pass()
	g.wantAnsweredOnce(ask, delivery)
}

func TestALineWhoseReplicaDiedIsAnsweredOnceByTheNextReplica(t *testing.T) {
	t.Parallel()
	for name, after := range map[string]bool{"before the road": false, "after the road stored the answer": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newAnswerRig(t)
			g.p.events.Answering(&diesAt{Answers: g.road(g.p), after: after})
			ask := g.question("Which environment?")
			delivery := g.say(g.p, slackKai, "use staging")
			next := g.replica(nil)
			next.events.Answering(g.road(next))
			next.pass()
			g.wantAnsweredOnce(ask, delivery)
		})
	}
}

func TestTheSameLineOnTwoReplicasAtOneInstantAnswersOnce(t *testing.T) {
	t.Parallel()
	for i := range 20 {
		t.Run(fmt.Sprintf("run %d", i), func(t *testing.T) {
			t.Parallel()
			g := newAnswerRig(t)
			ask := g.question("Which environment?")
			at := newRace("reclaim")
			a, b := g.replica(at.side("", true)), g.replica(at.side("", false))
			a.events.Answering(g.road(a))
			b.events.Answering(g.road(b))
			sent := g.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: "use staging", ThreadTS: g.root.TS})
			g.waitAcks(2)
			both(a, b)
			g.wantAnsweredOnce(ask, sent.EventID)
		})
	}
}
