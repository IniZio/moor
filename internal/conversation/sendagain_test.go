package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

// oneAsk is the one answered ask of a task, whose typing failed.
type oneAsk struct{ a domain.Ask }

func (o *oneAsk) List(context.Context, domain.TaskID) ([]domain.Ask, error) {
	return []domain.Ask{o.a}, nil
}

func (o *oneAsk) Claim(context.Context, domain.TaskID, int64) (domain.Ask, error) { return o.a, nil }

func (o *oneAsk) Deliver(_ context.Context, _ domain.TaskID, _ int64, d domain.AnswerDelivery, _ string) (domain.Ask, error) {
	o.a.Delivery = d
	return o.a, nil
}

// parkedRig is a thread's task whose agent asked a person and gave up its slot, on the real task service, with the
// conversation service a person sends its answer again through.
type parkedRig struct {
	t     *testing.T
	mem   *tasktest.Memory
	clock *tasktest.Clock
	svc   *task.Service
	asks  *oneAsk
	talk  *Service
	id    domain.TaskID
	turn  int64
}

func newParkedRig(t *testing.T) *parkedRig {
	t.Helper()
	mem, clock := tasktest.NewMemory(), tasktest.NewClock(time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC))
	svc := task.New(mem, clock, task.Config{TimeLimit: time.Hour, KeepWindow: 24 * time.Hour, AskExpiry: 24 * time.Hour})
	g := &parkedRig{t: t, mem: mem, clock: clock, svc: svc, id: "thread-1"}
	g.asks = &oneAsk{a: domain.Ask{ID: 1, Task: g.id, Kind: domain.AskQuestion, Text: "Which one?", Answered: true, Delivery: domain.AnswerUndelivered}}
	g.talk = New(Deps{Tasks: mem, Act: svc, Asks: g.asks})
	g.ok(svc.StartByPerson(context.Background(), task.StartInput{ID: g.id, Repo: domain.Repo{Host: "forge.example", Path: "acme/app"}, Prompt: "look at it", By: "ann", InThread: true}))
	g.report(task.Report{Kind: task.SlotTaken})
	g.report(task.Report{Kind: task.PartsUp})
	g.report(task.Report{Kind: task.Working, Turn: 0})
	g.ok(svc.Asked(context.Background(), g.id))
	g.endTurnAndPark()
	if got := g.get(); got.Awaits != domain.AwaitsParked {
		t.Fatalf("the asking thread awaits %q ten minutes on, want it parked", got.Awaits)
	}
	return g
}

func (g *parkedRig) ok(_ task.Outcome, err error) {
	g.t.Helper()
	if err != nil {
		g.t.Fatal(err)
	}
}

func (g *parkedRig) get() domain.Task {
	g.t.Helper()
	got, err := g.mem.Load(context.Background(), g.id)
	if err != nil {
		g.t.Fatal(err)
	}
	return got
}

func (g *parkedRig) report(r task.Report) {
	g.t.Helper()
	r.Run, r.Runner = g.get().Run, "r1"
	g.ok(g.svc.Report(context.Background(), g.id, r))
}

// endTurnAndPark ends the agent's turn and lets ten minutes pass, so a task that holds its slot gives it up.
func (g *parkedRig) endTurnAndPark() {
	g.t.Helper()
	g.turn++
	g.report(task.Report{Kind: task.TurnEnded, Turn: g.turn})
	g.clock.Advance(domain.ParkAfter)
	if _, err := g.svc.TimeLimit(context.Background(), g.id); err != nil && !errors.Is(err, domain.ErrRefused) {
		g.t.Fatal(err)
	}
}

// slotBack gives the task its slot again when it asks for one.
func (g *parkedRig) slotBack() {
	g.t.Helper()
	if g.get().WantsSlot() {
		g.report(task.Report{Kind: task.SlotBack})
	}
}

// selfTurn is a turn the agent's session begins by itself, and tells whether the task held its slot in it.
func (g *parkedRig) selfTurn() bool {
	g.t.Helper()
	g.report(task.Report{Kind: task.Working, Turn: g.turn})
	g.slotBack()
	got := g.get()
	held := got.State.Live() && !got.HoldsNoSlot()
	g.clock.Advance(time.Minute)
	g.endTurnAndPark()
	return held
}

// notes counts the task's note rows whose text is text.
func (g *parkedRig) notes(text string) int {
	n := 0
	for _, r := range g.mem.Events(g.id) {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && d.Text == text {
			n++
		}
	}
	return n
}

func (g *parkedRig) sendAgain() error {
	g.t.Helper()
	_, err := g.talk.Deliver(context.Background(), g.asks.a, "mei")
	return err
}

var beganByItself = domain.NoteText(domain.PhaseSlotAsked, domain.BeganByItself)

// A person who sends an answer again to a parked thread whose agent woke itself twice is never refused: the slot is
// asked, the answer waits for it to be typed, and the agent's one slot-back by itself is given back.
func TestAPersonSendsAnAnswerAgainToAThreadWhoseAgentWokeItselfTwice(t *testing.T) {
	t.Parallel()
	g := newParkedRig(t)
	if !g.selfTurn() || g.selfTurn() {
		t.Fatal("the agent's own turns: want the first on its slot and the second left parked")
	}
	if err := g.sendAgain(); err != nil {
		t.Fatalf("send again: %v, want the slot asked", err)
	}
	if got := g.get(); !got.WantsSlot() || g.asks.a.Delivery != domain.AnswerDue {
		t.Fatalf("after send again: awaits %q, answer %q; want the slot asked and the answer due", got.Awaits, g.asks.a.Delivery)
	}
	g.slotBack()
	if got := g.get(); got.HoldsNoSlot() || g.asks.a.Delivery != domain.AnswerDue {
		t.Fatalf("with the slot back: awaits %q, answer %q; want its slot held and the answer due for its machine to type", got.Awaits, g.asks.a.Delivery)
	}
	g.endTurnAndPark()
	if !g.selfTurn() {
		t.Fatalf("the agent's next turn by itself: awaits %q, want its slot taken, as a person's input gave the slot-back again", g.get().Awaits)
	}
}

// A person who sends an answer again to a fresh parked thread asks for its slot as a person: no row says its agent began
// a turn, and the agent's own one slot-back is still there after.
func TestAPersonSendsAnAnswerAgainToAFreshParkedThread(t *testing.T) {
	t.Parallel()
	g := newParkedRig(t)
	if err := g.sendAgain(); err != nil {
		t.Fatalf("send again: %v, want the slot asked", err)
	}
	if n := g.notes(beganByItself); n != 0 || g.notes(domain.NoteText(domain.PhaseSlotAsked, domain.AnswerSentAgain)) != 1 {
		t.Fatalf("after send again: %d rows say its agent began a turn; want none, and one that says a person sent the answer again", n)
	}
	g.slotBack()
	g.endTurnAndPark()
	if !g.selfTurn() || g.notes(beganByItself) != 1 {
		t.Fatalf("the agent's own turn after: %d rows, awaits %q; want its one slot-back by itself taken", g.notes(beganByItself), g.get().Awaits)
	}
}
