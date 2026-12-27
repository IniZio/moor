package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// newTestServer serves the rig's portal over HTTP, so the fake delivers to it the way GitHub does.
func newTestServer(t *testing.T, r *hookRig) githubtest.Hook {
	t.Helper()
	srv := httptest.NewServer(r.handler)
	t.Cleanup(srv.Close)
	return githubtest.Hook{URL: srv.URL + "/hooks/github", Secret: hookSecret}
}

// oneConn caps the portal's pool at one connection, so a call that holds one and asks the pool for a second waits
// until its deadline instead of passing.
func oneConn(c *config) { c.dbMaxConns = 1 }

// soon is a deadline long enough for a call that holds one connection at a time.
func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestADeliveryOnAColdRepositoryListNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := hookRigOf(t, defaultHome(), true, oneConn)
	q := signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret)
	q.ctx = soon(t)
	r.do(q).has(t, http.StatusAccepted, "started 2 of 2")
}

func TestAPublishNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/pr-evidence.yaml": evidenceSpec + "harness: cursor\n"}, oneConn)
	r.portal.repos.Refresh(context.Background())
	id := r.hook("d-1", "opened", "5f0e2b19c4d7").Tasks[0]
	r.running(id)
	_, err := r.portal.answers.Publish(soon(t), domain.TaskID(id), task.PublishInput{Line: "Five of five flows passed.", EntryURL: "https://results.example/pages/" + id, Digest: "d1"})
	if err != nil {
		t.Fatal(err)
	}
	if c := r.fake.Comments(); len(c) != 1 || !strings.Contains(c[0].Body, "Five of five flows passed.") {
		t.Errorf("comments = %+v", c)
	}
}

// onOneConnection runs route, which sends a delivery to a portal whose pool holds one connection, and fails the test when
// it has not answered within a bound: a route that holds the connection in its transaction and asks the pool for a second
// waits for its context instead, which ends then.
func onOneConnection(t *testing.T, name string, route func(ctx context.Context)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); route(ctx) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		cancel()
		<-done
		t.Fatalf("%s: no answer in 20s on a pool of one connection: its transaction holds the connection and asks the pool for another", name)
	}
}

// Apply holds one connection at a time, so a pool of one ends it.
func TestAnApplyNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := newClaimRig(t, 1, 0)
	ask := r.proposal()
	onOneConnection(t, "Apply", func(context.Context) {
		if got, err := r.decide(ask, domain.ApplyAnswer); err != nil || got.Answer != domain.ApplyAnswer {
			t.Errorf("Apply: %+v, %v; want it applied", got, err)
		}
	})
}

// Every way a GitHub comment reaches the inbound service holds one connection at a time: a mention that waits for its
// writer to connect, one that starts its thread's task, one that reaches that task, and the waiting one resumed.
func TestEachGitHubCommentRouteNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := hookRigOf(t, defaultHome(), true, oneConn)
	r.fake.SetApp("moor-app", "Moor App")
	r.fake.SetPermission(shopName, "kai", "write")
	r.fake.SetPermission(shopName, "ana", "write")
	r.link("kai", "Mia")
	hook := newTestServer(t, r)
	send := func(name string, ev githubtest.CommentEvent, want string) {
		t.Helper()
		onOneConnection(t, name, func(context.Context) {
			if got := sendAll(t, r.fake, ev, hook)[0]; !strings.HasPrefix(got.Outcome, want) {
				t.Errorf("%s: outcome %q, want %q", name, got.Outcome, want)
			}
		})
	}
	send("a mention that waits", githubtest.CommentEvent{Repo: shopName, Number: 41, Issue: true, Commenter: "ana", Body: "@moor-app look", DeliveryID: "one-wait"}, "waiting: ")
	send("a mention that starts", githubtest.CommentEvent{Repo: shopName, Number: 90, Commenter: "kai", Body: "@moor-app why?", DeliveryID: "one-start"}, "started task ")
	send("a mention that hears", githubtest.CommentEvent{Repo: shopName, Number: 90, Commenter: "kai", Body: "@moor-app and?", DeliveryID: "one-hear"}, "passed to task ")
	r.link("ana", "Ana")
	waiting := r.fake.Comments()[0]
	onOneConnection(t, "Resume", func(ctx context.Context) {
		res, err := r.portal.events.Resume(ctx, "Ana", github.Source, shopWeb, waiting.ID)
		if err != nil || !strings.HasPrefix(res.Outcome, "started task ") {
			t.Errorf("Resume: %+v, %v; want the waiting mention started", res, err)
		}
	})
}

// Every way a Slack delivery reaches the inbound service holds one connection at a time: a line that starts its thread's
// task, one that reaches it, and a repository pick. The task config's reads stand for the portal's, which read the pool.
func TestEachSlackRouteNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.conns = 1
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	pass := func(name, key, want string) {
		t.Helper()
		onOneConnection(t, name, func(ctx context.Context) { p.events.ReadKept(ctx, slack.Source, p.front.reader) })
		if got := p.outcome(t, key); !strings.HasPrefix(got, want) {
			t.Errorf("%s: outcome %q, want %q", name, got, want)
		}
	}
	root := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	pass("a line that starts", root.EventID, "started task ")
	line := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: "also the footer", ThreadTS: root.TS})
	r.waitAcks(2)
	pass("a line that hears", line.EventID, "passed to task ")
	asks := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.waitAcks(3)
	pass("a line that asks", asks.EventID, "asked which repository")
	r.press(slackKai, asks.TS, slackAPI)
	r.waitAcks(4)
	pass("a pick", r.newPick(map[string]bool{}), "started task ")
}

// A line in a task's thread holds one connection at a time with the answer route wired: a steer with no question open,
// and a line that answers the one open question.
func TestEachThreadLineNeedsOneConnection(t *testing.T) {
	t.Parallel()
	g := newAnswerRigOn(t, 1)
	pass := func(name, text, want string) {
		t.Helper()
		sent := g.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: text, ThreadTS: g.root.TS})
		g.posted++
		g.waitAcks(1 + g.posted)
		onOneConnection(t, name, func(ctx context.Context) { g.p.events.ReadKept(ctx, slack.Source, g.p.front.reader) })
		if got := g.p.outcome(t, sent.EventID); !strings.HasPrefix(got, want) {
			t.Errorf("%s: outcome %q, want %q", name, got, want)
		}
	}
	pass("a steer with no question open", "also the footer", "passed to task ")
	ask := g.question("Which environment?")
	pass("a line that answers", "use staging", "answered ask "+strconv.FormatInt(ask.ID, 10)+" ")
}

// A start that posts its status and a pick that turns its card into the status hold one connection at a time as well:
// the card is shown once the route's transaction committed, and what it reads it reads then.
func TestEachSlackRouteWithItsStatusNeedsOneConnection(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.conns = 1
	p := linkedReplica(t, r)
	p.status.runner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
	pass := func(name, key, want string) {
		t.Helper()
		onOneConnection(t, name, func(ctx context.Context) { p.events.ReadKept(ctx, slack.Source, p.front.reader) })
		if got := p.outcome(t, key); !strings.HasPrefix(got, want) {
			t.Errorf("%s: outcome %q, want %q", name, got, want)
		}
	}
	root := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	pass("a start with its status", root.EventID, "started task ")
	asks := r.mention(slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.waitAcks(2)
	pass("a line that asks with its card", asks.EventID, "asked which repository")
	r.press(slackKai, asks.TS, slackAPI)
	r.waitAcks(3)
	pass("a pick with its status", r.newPick(map[string]bool{}), "started task ")
	if r.posts() != 2 || r.updates() != 1 {
		t.Errorf("%d posts and %d edits, want the status and the card posted and the card turned into a status", r.posts(), r.updates())
	}
}

// readsThePool has each read of cfg that a start makes also read db, as the portal's own do: the settings, the agent keys
// and the repository settings are rows there.
func readsThePool(cfg task.Config, db *store.Store) task.Config {
	read := func(ctx context.Context) error {
		_, _, err := db.PersonOf(ctx, domain.Account{Surface: domain.SurfaceGitHub, ID: "0"})
		return err //nolint:wrapcheck // a test's stand-in read
	}
	own, forge := cfg.OwnKey, cfg.PromptForge
	cfg.OwnKey = func(ctx context.Context, who domain.Person, harness string) error {
		if err := read(ctx); err != nil {
			return err
		}
		return own(ctx, who, harness)
	}
	cfg.PromptForge = func(ctx context.Context, repo domain.Repo) ([]domain.ForgeGrant, int, error) {
		if err := read(ctx); err != nil {
			return nil, 0, err
		}
		return forge(ctx, repo)
	}
	cfg.Admit = func(ctx context.Context, _ domain.Repo) error { return read(ctx) }
	return cfg
}
