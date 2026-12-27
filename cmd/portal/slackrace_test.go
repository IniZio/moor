package main

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
)

// race orders two replicas' transactions at one store call: the first replica makes the call and holds its transaction
// open until the second has made the same call, which Postgres then holds on the first's row, and a little longer.
type race struct {
	method          string
	firstDid, secIn chan struct{}
	firstOnce       sync.Once
	secOnce         sync.Once
}

func newRace(method string) *race {
	return &race{method: method, firstDid: make(chan struct{}), secIn: make(chan struct{})}
}

// racer is a replica's store in a race: it lists only the delivery only, as if this replica picked that one, and orders
// its call to method against the other replica's.
type racer struct {
	inbound.SaidStore
	only  string
	race  *race
	first bool
}

func (r *race) side(only string, first bool) func(inbound.SaidStore) inbound.SaidStore {
	return func(s inbound.SaidStore) inbound.SaidStore {
		return racer{SaidStore: s, only: only, race: r, first: first}
	}
}

func (g racer) UnreadInbound(ctx context.Context, source domain.EventSource, limit int) ([]domain.InboundEvent, error) {
	evs, err := g.SaidStore.UnreadInbound(ctx, source, limit)
	if g.only == "" {
		return evs, err //nolint:wrapcheck // the store names it
	}
	return slices.DeleteFunc(evs, func(ev domain.InboundEvent) bool { return ev.DeliveryID != g.only }), err
}

func (g racer) InSaidTx(ctx context.Context, fn func(inbound.Tx) error) error {
	return g.SaidStore.InSaidTx(ctx, func(tx inbound.Tx) error { return fn(racerTx{tx, g}) }) //nolint:wrapcheck // the store names it
}

type racerTx struct {
	inbound.Tx
	g racer
}

func (t racerTx) around(method string, call func() (bool, error)) (bool, error) {
	r := t.g.race
	if r.method != method {
		return call()
	}
	if t.g.first {
		ok, err := call()
		r.firstOnce.Do(func() {
			close(r.firstDid)
			<-r.secIn
			time.Sleep(150 * time.Millisecond)
		})
		return ok, err
	}
	r.secOnce.Do(func() {
		<-r.firstDid
		close(r.secIn)
	})
	return call()
}

func (t racerTx) ReclaimInbound(ctx context.Context, source domain.EventSource, delivery, outcome string) (bool, error) {
	return t.around("reclaim", func() (bool, error) { return t.Tx.ReclaimInbound(ctx, source, delivery, outcome) })
}

func (t racerTx) OpenThread(ctx context.Context, k domain.ThreadKey, th domain.Thread, at time.Time) (bool, error) {
	return t.around("open", func() (bool, error) { return t.Tx.OpenThread(ctx, k, th, at) })
}

func (t racerTx) StartThread(ctx context.Context, k domain.ThreadKey, id domain.TaskID) (bool, error) {
	return t.around("start", func() (bool, error) { return t.Tx.StartThread(ctx, k, id) })
}

// both runs a pass on each replica at once and waits for the two.
func both(a, b *slackReplica) {
	var wg sync.WaitGroup
	wg.Go(a.pass)
	wg.Go(b.pass)
	wg.Wait()
}

func TestTheSameDeliveryOnTwoReplicasStartsOneTask(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	sent := slacktest.Sent{EventID: "EvTWICE"}
	at := newRace("reclaim")
	a, b := r.replica(at.side("", true)), r.replica(at.side("", false))
	a.linked(t)
	b.linked(t)
	if !r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatal("want two links, one per replica")
	}
	sent = r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: sent.EventID})
	if err := r.fake.Redeliver(sent.EnvelopeID); err != nil {
		t.Fatal(err)
	}
	r.waitAcks(2)
	if acks := r.fake.Acks(); acks[0].Conn == acks[1].Conn {
		t.Fatalf("acks %+v, want each replica given the envelope and acking it", acks)
	}
	both(a, b)
	if n := r.count("SELECT count(*) FROM tasks"); n != 1 {
		t.Fatalf("%d tasks, want one", n)
	}
	th, _ := a.thread(t, shopChan+"/"+sent.TS)
	if out := a.outcome(t, sent.EventID); th.Task == "" || out != "started task "+string(th.Task)+" on github.com/oursky/shop-web" {
		t.Errorf("thread %+v, outcome %q", th, out)
	}
}

// atOnce is two people's lines in one new thread, each routed by its own replica at the same instant.
type atOnce struct {
	name, channel string
	first, second string
	wantTasks     int
	wantSecond    func(task domain.TaskID) string
}

func TestTwoPeopleMentioningInOneNewThreadAtOnceMakeOneTask(t *testing.T) {
	t.Parallel()
	cases := []atOnce{
		{"kai first: mei's line reaches kai's task", shopChan, slackKai, slackMei, 1, func(id domain.TaskID) string { return "passed to task " + string(id) }},
		{"mei first: kai's line reaches mei's task", shopChan, slackMei, slackKai, 1, func(id domain.TaskID) string { return "passed to task " + string(id) }},
		{"a thread that asks which repository refuses the other's line", bothChan, slackKai, slackMei, 0, func(domain.TaskID) string {
			return "refused: Only Kai can pick: the task runs on Kai's key."
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

func (c atOnce) run(t *testing.T) {
	t.Helper()
	r := newSlackRig(t)
	keeper := r.replica(nil)
	keeper.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root := r.mention(slacktest.Mention{Channel: c.channel, User: c.first, Text: slackLine})
	reply := r.mention(slacktest.Mention{Channel: c.channel, User: c.second, Text: "and the footer", ThreadTS: root.TS})
	r.waitAcks(2)
	at := newRace("open")
	both(r.replica(at.side(root.EventID, true)), r.replica(at.side(reply.EventID, false)))
	if n := r.count("SELECT count(*) FROM tasks"); n != c.wantTasks {
		t.Fatalf("%d tasks, want %d and never a second", n, c.wantTasks)
	}
	th, found := keeper.thread(t, c.channel+"/"+root.TS)
	if !found || th.StartedBy != personOf(c.first) {
		t.Fatalf("thread %+v %v, want it opened by the first", th, found)
	}
	if out := keeper.outcome(t, reply.EventID); out != c.wantSecond(th.Task) {
		t.Errorf("the second line's outcome %q, want %q", out, c.wantSecond(th.Task))
	}
}

func personOf(user string) domain.Person {
	if user == slackKai {
		return kaiPerson
	}
	return "mei@example.com"
}

// waitingThread has Kai mention in #both, which two repositories name, so the thread waits for a pick.
func waitingThread(t *testing.T, r *slackRig, p *slackReplica) slacktest.Sent {
	t.Helper()
	root := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if out := p.outcome(t, root.EventID); out != "asked which repository: github.com/oursky/shop-api, github.com/oursky/shop-docs" {
		t.Fatalf("outcome %q, want moor to ask which repository", out)
	}
	return root
}

func (r *slackRig) press(user, ts string, repo domain.Repo) string {
	r.t.Helper()
	sent, err := r.fake.PressButton(slacktest.Press{User: user, Channel: bothChan, MessageTS: ts, ActionID: slack.PickAction, Value: repo.String()})
	if err != nil {
		r.t.Fatal(err)
	}
	return sent.EnvelopeID
}

func TestOnlyTheStartersPickStartsInEitherOrder(t *testing.T) {
	t.Parallel()
	for name, order := range map[string][]string{"kai first": {slackKai, slackMei}, "mei first": {slackMei, slackKai}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pressInOrder(t, order)
		})
	}
}

// pressInOrder has Kai and Mei press the repository choice of Kai's waiting thread in order, one pass after each.
func pressInOrder(t *testing.T, order []string) {
	t.Helper()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root := waitingThread(t, r, p)
	outcomes, seen := map[string]string{}, map[string]bool{}
	for i, who := range order {
		r.press(who, root.TS, slackAPI)
		r.waitAcks(2 + i)
		key := r.newPick(seen)
		p.pass()
		outcomes[who] = p.outcome(t, key)
	}
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	if r.count("SELECT count(*) FROM tasks") != 1 || outcomes[slackKai] != "started task "+string(th.Task)+" on github.com/oursky/shop-api" {
		t.Errorf("thread %+v, outcomes %v, want Kai's press to start one task", th, outcomes)
	}
	if outcomes[slackMei] != "refused: Only Kai can pick: the task runs on Kai's key." {
		t.Errorf("Mei's press: %q, want the design's sentence", outcomes[slackMei])
	}
}

func TestTwoPressesOfTheStarterAtOnceStartOneTask(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	root := waitingThread(t, r, p)
	seen := map[string]bool{}
	r.press(slackKai, root.TS, slackAPI)
	r.waitAcks(2)
	first := r.newPick(seen)
	r.press(slackKai, root.TS, slackDocs)
	r.waitAcks(3)
	second := r.newPick(seen)
	at := newRace("start")
	both(r.replica(at.side(first, true)), r.replica(at.side(second, false)))
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	if n := r.count("SELECT count(*) FROM tasks"); n != 1 {
		t.Fatalf("%d tasks, want one", n)
	}
	if out := p.outcome(t, second); out != "refused: task "+string(th.Task)+" already started" {
		t.Errorf("the second press: %q, want it to find the task the first started", out)
	}
}

// newPick is the key of the one press kept that is not among seen, which it adds to seen.
func (r *slackRig) newPick(seen map[string]bool) string {
	r.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "SELECT delivery_id FROM inbound_events WHERE delivery_id LIKE 'pick:%'")
	if err != nil {
		r.t.Fatal(err)
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		r.t.Fatal(err)
	}
	var fresh []string
	for _, k := range keys {
		if !seen[k] {
			fresh = append(fresh, k)
		}
	}
	if len(fresh) != 1 {
		r.t.Fatalf("new presses kept %v, want one", fresh)
	}
	seen[fresh[0]] = true
	return fresh[0]
}

func TestALineInTheThreadOfAnEndedTaskReopensItAndAStoppedOneAnswersWhy(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	ctx := context.Background()
	ok := func(_ task.Outcome, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func(acks int) (slacktest.Sent, domain.TaskID) {
		root := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
		r.waitAcks(acks)
		p.pass()
		th, _ := p.thread(t, shopChan+"/"+root.TS)
		ok(p.tasks.Report(ctx, th.Task, task.Report{Kind: task.SlotTaken, Runner: "r1"}))
		ok(p.tasks.Report(ctx, th.Task, task.Report{Kind: task.PartsUp, Run: 1, Runner: "r1"}))
		return root, th.Task
	}
	ended, endedID := start(1)
	ok(p.tasks.Publish(ctx, endedID, task.PublishInput{Line: "it works", EntryURL: "https://pages.example/d1", Digest: "d1"}))
	ok(p.tasks.End(ctx, endedID))
	r.clock.Advance(slackCfg.KeepWindow)
	ok(p.tasks.Released(ctx, endedID))
	stopped, stoppedID := start(2)
	ok(p.tasks.Cancel(ctx, stoppedID))
	again := r.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: "also the footer", ThreadTS: ended.TS})
	late := r.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: "also the footer", ThreadTS: stopped.TS})
	r.waitAcks(4)
	p.pass()
	if out := p.outcome(t, again.EventID); out != "passed to task "+string(endedID)+", which starts again" {
		t.Errorf("a line to the ended task: %q", out)
	}
	if got, _ := p.db.Load(ctx, endedID); got.State != domain.Queued || got.StartedBy != kaiPerson {
		t.Errorf("the ended task is %s started by %s, want it queued again on Kai's key", got.State, got.StartedBy)
	}
	if out := p.outcome(t, late.EventID); out != "not passed: "+domain.SaidStopped {
		t.Errorf("a line to the stopped task: %q", out)
	}
}
