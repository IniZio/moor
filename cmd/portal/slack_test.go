package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/task/tasktest"
)

const (
	slackKai  = "U0KAI"
	slackMei  = "U0MEI"
	shopChan  = "C0SHOP"
	bothChan  = "C0BOTH"
	quietChan = "C0QUIET"
	kaiPerson = domain.Person("kai@example.com")
	slackLine = "fix the login copy"
	// slackPublic is the address the portal says it has, which its cards link to.
	slackPublic = "https://moor.test"
)

var (
	slackWeb  = domain.Repo{Host: "github.com", Path: "oursky/shop-web"}
	slackAPI  = domain.Repo{Host: "github.com", Path: "oursky/shop-api"}
	slackDocs = domain.Repo{Host: "github.com", Path: "oursky/shop-docs"}
	// slackChannels is the slack key of each repository's settings: #shop by name for the web, #both by id and by name.
	slackChannels = map[domain.Repo]string{slackWeb: "#shop", slackAPI: bothChan, slackDocs: "#both"}
	slackCfg      = task.Config{TimeLimit: time.Hour, KeepWindow: 24 * time.Hour}
	// errBadSettings is how a repository's settings that do not parse read.
	errBadSettings = &domain.InvalidSettingsError{Problems: []domain.SettingsProblem{{Line: 3, Message: "bad"}}}
)

// slackRig is a fake Slack workspace with Kai and Mei, and a Postgres that every replica of it shares.
type slackRig struct {
	t     *testing.T
	dsn   string
	fake  *slacktest.Fake
	clock *tasktest.Clock
	known func(context.Context, domain.Person) (bool, error)
	// broken names the repositories whose settings do not read.
	broken map[domain.Repo]bool
	// marked names the repositories whose slack key marks them the default of their channel. stored makes the replicas
	// read each repository's saved settings instead of slackChannels and marked.
	marked map[domain.Repo]bool
	stored bool
	mu     sync.Mutex
	keys   map[domain.Person]bool
	// hands and seen are the portal's hands a replica gives its inbound service, nil for none.
	hands inbound.Hands
	seen  inbound.Seen
	// conns caps each replica's pool, 0 for the store's default.
	conns int32
	// cards makes the replicas show what a route decided, as the portal does; lines has them edit a status at each move of
	// its task, not at its end alone; statusWrap stands between them and the store of statuses.
	cards      bool
	lines      bool
	statusWrap func(statusStore) statusStore
	// grants are what a prompt start is granted on its repository.
	grants []domain.ForgeGrant
	// home is where a thread's task with no repository starts, admitted each repository Admit read.
	home       domain.Repo
	admitted   []domain.Repo
	notByEmail bool
}

func newSlackRig(t *testing.T, opts ...slacktest.Option) *slackRig {
	t.Helper()
	f := slacktest.NewForTest(t, opts...)
	f.SetResendAfter(0)
	f.AddChannel(slacktest.Channel{ID: shopChan, Name: "shop"})
	f.AddChannel(slacktest.Channel{ID: bothChan, Name: "both"})
	f.AddChannel(slacktest.Channel{ID: quietChan, Name: "quiet"})
	f.AddUser(slacktest.User{ID: slackKai, Name: "kai", DisplayName: "Kai", Email: string(kaiPerson)})
	f.AddUser(slacktest.User{ID: slackMei, Name: "mei", DisplayName: "Mei", Email: "mei@example.com"})
	return &slackRig{
		t: t, dsn: pgtest.SchemaDSN(t), fake: f, clock: tasktest.NewClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)),
		known: knownBySignIn(signInOIDC), keys: map[domain.Person]bool{kaiPerson: true, "mei@example.com": true},
	}
}

func (r *slackRig) setKey(p domain.Person, has bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys[p] = has
}

func (r *slackRig) ownKey(_ context.Context, who domain.Person, harness string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.keys[who] {
		return &domain.MissingKeyError{Agent: harness, Key: harness}
	}
	return nil
}

func (r *slackRig) config() task.Config {
	c := slackCfg
	c.OwnKey = r.ownKey
	c.Admit = r.admit
	c.PromptForge = func(_ context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
		if r.broken[repo] {
			return nil, 0, errBadSettings
		}
		return r.grants, 0, nil
	}
	return c
}

// slackReplica is one portal's part in Slack: its own pool on the shared database, its inbound service and its front.
type slackReplica struct {
	db     *store.Store
	events *inbound.Service
	front  *slackFront
	tasks  *task.Service
	// status and ends are the replica's cards and the watcher of its tasks' ends, nil unless the rig shows cards.
	status *slackStatus
	ends   *endEdits
}

// replica makes a portal replica. wrap, when given, stands between the inbound service and the store, so a test can
// order two replicas' transactions.
func (r *slackRig) replica(wrap func(inbound.SaidStore) inbound.SaidStore) *slackReplica {
	r.t.Helper()
	db, err := store.OpenIn(context.Background(), r.dsn, "", cmp.Or(r.conns, store.DefaultMaxConns))
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(db.Close)
	var said inbound.SaidStore = saidStore{db}
	if wrap != nil {
		said = wrap(said)
	}
	allowed := func(context.Context) ([]domain.Repo, error) { return []domain.Repo{slackWeb, slackAPI, slackDocs}, nil }
	cfg := r.config()
	if r.conns > 0 {
		cfg = readsThePool(cfg, db)
	}
	cards, status := r.statusOf(db, allowed)
	events := inbound.New(inbound.Deps{
		Store: txStore{db}, Numbers: db, Clock: r.clock, Config: cfg, Allowed: allowedList(allowed), Settled: db, Said: said, Known: r.known, Hands: r.hands, Seen: r.seen, Threads: db,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Cards: cards, Line: lineFor(db, status), HomeRepo: r.home,
	})
	front := newSlackFront(slackSetup{
		api: r.fake.API(), appToken: func(context.Context) (string, error) { return slacktest.AppToken, nil },
		botToken: func(context.Context) (string, error) { return slacktest.BotToken, nil },
		repos:    slackRepos{allowed: allowed, spec: r.specOf(db)}, events: events, links: db,
	})
	rep := &slackReplica{db: db, events: events, front: front, tasks: task.New(db, r.clock, r.config()), status: status}
	if status != nil {
		status.notes, rep.ends = rep.tasks, newEndEdits(db, map[string]endEditor{string(slack.Source): status})
		rep.watch(r.lines)
	}
	return rep
}

type allowedList func(context.Context) ([]domain.Repo, error)

func (a allowedList) Allowed(ctx context.Context) ([]domain.Repo, error) { return a(ctx) }

// linked runs the replica's socket, and no pass, until the test ends: the test runs the passes itself.
func (p *slackReplica) linked(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.front.link(ctx, nil) }()
	t.Cleanup(func() { cancel(); <-done })
}

// pass reads the kept deliveries once, then waits for the cards it showed off the pass.
func (p *slackReplica) pass() {
	p.events.ReadKept(context.Background(), slack.Source, p.front.reader)
	if p.status != nil {
		p.status.wait()
	}
}

func (r *slackRig) mention(m slacktest.Mention) slacktest.Sent {
	r.t.Helper()
	sent, err := r.fake.SendMention(m)
	if err != nil {
		r.t.Fatal(err)
	}
	return sent
}

func (r *slackRig) waitAcks(n int) {
	r.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if len(r.fake.Acks()) >= n {
			return
		}
	}
	r.t.Fatalf("%d acks, want %d", len(r.fake.Acks()), n)
}

func (p *slackReplica) outcome(t *testing.T, key string) string {
	t.Helper()
	ev, _, err := p.db.Inbound(context.Background(), slack.Source, key)
	if err != nil {
		t.Fatal(err)
	}
	return ev.Outcome
}

func (p *slackReplica) thread(t *testing.T, root string) (domain.Thread, bool) {
	t.Helper()
	th, found, err := p.db.Thread(context.Background(), domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + root})
	if err != nil {
		t.Fatal(err)
	}
	return th, found
}

func (r *slackRig) count(query string) int {
	r.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	if err := conn.QueryRow(ctx, query).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func TestAMentionIsKeptBeforeItsAckAndStartsATaskOnTheChannelsRepository(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	if got := p.outcome(t, sent.EventID); got != domain.UnreadDelivery {
		t.Fatalf("outcome %q before any pass, want the delivery kept as it came", got)
	}
	p.pass()
	th, found := p.thread(t, shopChan+"/"+sent.TS)
	if !found || th.Task == "" || th.StartedBy != kaiPerson {
		t.Fatalf("thread %+v %v, want one started by Kai with its task", th, found)
	}
	got, err := p.db.Load(context.Background(), th.Task)
	if err != nil || got.Repo != slackWeb || got.StartedBy != kaiPerson || domain.PromptText(got.Prompt) != slackLine {
		t.Fatalf("task %+v %v, want Kai's prompt start on shop-web", got, err)
	}
	if out := p.outcome(t, sent.EventID); out != "started task "+string(th.Task)+" on github.com/oursky/shop-web" {
		t.Errorf("outcome %q", out)
	}
	rows, _ := p.db.EventsAfter(context.Background(), th.Task, 0, 100)
	if target := domain.MentionedIn(rows).Target(); target == nil || target.Origin.Surface != "Slack" || target.Origin.Account != "Kai" {
		t.Errorf("mentions of the task: %+v, want Kai's Slack line open", domain.MentionedIn(rows))
	}
}

func TestAResendAfterTheCommitStoresNothingMoreAndStartsNothingMore(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvONCE"})
	r.waitAcks(1)
	p.pass()
	again := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvONCE"})
	if again.EnvelopeID == sent.EnvelopeID {
		t.Fatal("the fake resent in the same envelope, want a new one as Slack sends")
	}
	r.waitAcks(2)
	p.pass()
	if n := r.count("SELECT count(*) FROM inbound_events"); n != 1 {
		t.Errorf("%d deliveries kept, want the resend to store nothing more", n)
	}
	if n := r.count("SELECT count(*) FROM tasks"); n != 1 {
		t.Errorf("%d tasks, want one", n)
	}
}

func TestAKeptDeliveryNoPassReadIsRoutedByTheNextPass(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	crashed := r.replica(nil)
	crashed.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	next := r.replica(nil)
	next.pass()
	if out := next.outcome(t, sent.EventID); !strings.HasPrefix(out, "started task ") {
		t.Errorf("outcome %q, want the replica that never read it started by the next pass", out)
	}
}

func TestAStarterWithNoAgentKeyStartsNothingAndANewMentionTriesAgain(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.setKey(kaiPerson, false)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	first := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if out := p.outcome(t, first.EventID); out != "not started: "+domain.DefaultHarness+" needs your own key." {
		t.Errorf("outcome %q", out)
	}
	th, found := p.thread(t, shopChan+"/"+first.TS)
	if !found || th.Task != "" || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Fatalf("thread %+v %v, want it waiting with no task", th, found)
	}
	r.setKey(kaiPerson, true)
	again := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: "try again", ThreadTS: first.TS})
	r.waitAcks(2)
	p.pass()
	th, _ = p.thread(t, shopChan+"/"+first.TS)
	if out := p.outcome(t, again.EventID); th.Task == "" || out != "started task "+string(th.Task)+" on github.com/oursky/shop-web" {
		t.Errorf("thread %+v, outcome %q, want the new mention to start it", th, out)
	}
}

func TestASlackEmailNoMoorPersonHasIsRefusedNeverMatchedByName(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.known = knownBySignIn(signInGitHub)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if out := p.outcome(t, sent.EventID); out != "refused (an email no moor person has): "+domain.SaidNotMember {
		t.Errorf("outcome %q", out)
	}
	if _, found := p.thread(t, shopChan+"/"+sent.TS); found || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Error("a refused writer opened a thread or a task")
	}
}

func TestKnownBySignInTakesAnEmailOnlyUnderOpenID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mode string
		p    domain.Person
		want bool
	}{
		{signInOIDC, "kai@example.com", true},
		{signInOIDC, "kai", false},
		{signInOIDC, "github.com/1001", false},
		{signInGitHub, "kai@example.com", false},
		{signInHeader, "kai@example.com", false},
	}
	for _, c := range cases {
		if got, _ := knownBySignIn(c.mode)(context.Background(), c.p); got != c.want {
			t.Errorf("%s sign-in knows %q: %v, want %v", c.mode, c.p, got, c.want)
		}
	}
}

func TestAFailedLookupLeavesTheDeliveryKeptAndRetriedThenGivenUpInWords(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	once := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	r.fake.FailOnce("users.info", "internal_error")
	p.pass()
	if out := p.outcome(t, once.EventID); out != domain.UnreadDelivery {
		t.Fatalf("outcome %q after a failed lookup, want it kept", out)
	}
	p.pass()
	if out := p.outcome(t, once.EventID); !strings.HasPrefix(out, "started task ") {
		t.Fatalf("outcome %q, want the next pass to route it", out)
	}
	never := r.mention(slacktest.Mention{Channel: shopChan, User: slackMei, Text: slackLine})
	r.waitAcks(2)
	r.fake.Revoke(slacktest.BotToken)
	for range 4 {
		p.pass()
	}
	if out := p.outcome(t, never.EventID); out != domain.UnreadDelivery {
		t.Fatalf("outcome %q after four failed passes, want it still kept", out)
	}
	p.pass()
	if out := p.outcome(t, never.EventID); !strings.HasPrefix(out, "not read after 5 tries: ") || !strings.Contains(out, "token_revoked") {
		t.Errorf("outcome %q, want it given up after five passes with why", out)
	}
}

func TestWithNoAppLevelTokenThereIsNoSocketTheReasonIsKeptAndShutdownStopsIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		token func(context.Context) (string, error)
		want  string
	}{
		{"absent", func(context.Context) (string, error) { return "", domain.ErrNotFound }, "Slack is not connected: there is no app-level token"},
		{"refused", func(context.Context) (string, error) { return "xapp-wrong", nil }, "Slack is not connected: Slack refused the app-level token: the token is not valid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newSlackRig(t)
			p := r.replica(nil)
			p.front.sock.Token = c.token
			stopped := runFront(t, p.front)
			if got := waitLink(t, p.db, func(s string) bool { return s != "" }); got != c.want {
				t.Errorf("kept %q, want %q", got, c.want)
			}
			if n := r.fake.Connections(); n != 0 {
				t.Errorf("%d links open, want no socket", n)
			}
			stopped()
		})
	}
}

func TestTheSocketOpensOnTheSecretSaysSoAndStopsOnShutdown(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := r.replica(nil)
	if err := p.db.SetSurfaceLink(context.Background(), "slack", "Slack is not connected: there is no app-level token", time.Now()); err != nil {
		t.Fatal(err)
	}
	stopped := runFront(t, p.front)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	if got := waitLink(t, p.db, func(s string) bool { return s == "" }); got != "" {
		t.Errorf("kept %q once linked, want no reason", got)
	}
	stopped()
	if !r.fake.WaitConnections(0, 5*time.Second) {
		t.Errorf("%d links open after shutdown", r.fake.Connections())
	}
}

// runFront runs the whole front and gives what stops it, which fails the test when the front does not return.
func runFront(t *testing.T, f *slackFront) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.run(ctx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the front did not stop on shutdown")
		}
	})
	t.Cleanup(stop)
	return stop
}

func waitLink(t *testing.T, db *store.Store, ok func(string) bool) string {
	t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		reason, found, err := db.SurfaceLink(context.Background(), "slack")
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if got = reason; found && ok(reason) {
			return reason
		}
	}
	return got
}
