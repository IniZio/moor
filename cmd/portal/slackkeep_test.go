package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// A repository whose settings do not read is left out of every channel's lookup: a mention in #shop starts as ever, and
// a mention whose first word names that repository is answered with its settings sentence.
func TestARepositoryWhoseSettingsDoNotReadFailsOnlyTheMentionThatNamesIt(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.broken = map[domain.Repo]bool{slackDocs: true}
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	shop := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	named := r.mention(slacktest.Mention{Channel: quietChan, User: slackKai, Text: "shop-docs " + slackLine})
	r.waitAcks(2)
	p.pass()
	if out := p.outcome(t, shop.EventID); !strings.HasPrefix(out, "started task ") {
		t.Errorf("outcome in #shop %q, want a start despite shop-docs's settings", out)
	}
	want := "not started: oursky/shop-docs's settings do not read (line 3: bad). Fix them on Repositories, then start again."
	if out := p.outcome(t, named.EventID); out != want {
		t.Errorf("outcome of the mention naming shop-docs %q, want %q", out, want)
	}
}

// The lookup logs a repository whose settings do not read by its name, once however many mentions ask.
func TestARepositoryWhoseSettingsDoNotReadIsLoggedOnceByName(t *testing.T) {
	t.Parallel()
	a, b := domain.Repo{Host: "github.com", Path: "oursky/a"}, domain.Repo{Host: "github.com", Path: "oursky/b"}
	var logged bytes.Buffer
	r := newSlackRepos(func(context.Context) ([]domain.Repo, error) { return []domain.Repo{a, b}, nil },
		func(_ context.Context, sr domain.SettingsRepo) (domain.RepoSpec, error) {
			repo, _ := sr.Repo()
			if repo == b {
				return domain.RepoSpec{}, errors.New("repo spec v3: bad yaml")
			}
			return domain.RepoSpec{Slack: domain.SlackKey{Channel: "#shop"}}, nil
		}, slog.New(slog.NewTextHandler(&logged, nil)))
	for range 3 {
		if got, err := r.InChannel(context.Background(), slack.ChannelRef{ID: "C1", Name: "shop"}); err != nil || len(got) != 1 {
			t.Fatalf("InChannel = %v, %v; want [%v]", got, err, a)
		}
	}
	if n := strings.Count(logged.String(), "oursky/b"); n != 1 {
		t.Errorf("oursky/b logged %d times, want once:\n%s", n, logged.String())
	}
}

// A delivery's text is kept only until the delivery is finished, whether it started, was refused or asked. A thread's
// text is kept only while it asks which repository.
func TestTheTextOfAFinishedDeliveryAndOfAStartedThreadIsCleared(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.fake.AddUser(slacktest.User{ID: "U0GUS", Name: "gus", Guest: true, Email: "gus@example.com"})
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.mention(slacktest.Mention{Channel: shopChan, User: "U0GUS", Text: slackLine})
	asked := r.mention(slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	r.waitAcks(3)
	if n := r.count("SELECT count(*) FROM inbound_events WHERE body IS NOT NULL"); n != 3 {
		t.Fatalf("%d deliveries kept with their text before a pass, want 3", n)
	}
	p.pass()
	if n := r.count("SELECT count(*) FROM inbound_events WHERE body IS NOT NULL"); n != 0 {
		t.Errorf("%d finished deliveries still hold their text, want none", n)
	}
	if n := r.count("SELECT count(*) FROM threads WHERE line ? 'text'"); n != 1 {
		t.Errorf("%d threads hold their text, want only the one asking which repository", n)
	}
	if th, _ := p.thread(t, quietChan+"/"+asked.TS); th.Line.Text != slackLine {
		t.Errorf("asking thread %+v, want it waiting with its line", th)
	}
}

// A start moor refuses leaves its thread waiting with no text: a new mention brings the text again.
func TestARefusedStartLeavesItsThreadWithNoText(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.setKey(kaiPerson, false)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.waitAcks(1)
	p.pass()
	if th, found := p.thread(t, shopChan+"/"+sent.TS); !found || th.Task != "" || th.Line.Text != "" {
		t.Errorf("thread %+v %v, want it waiting with no text", th, found)
	}
}

// A delivery the envelope alone shows moor sets aside, a message not addressed to the bot or the bot's own mention, is
// stored as its key and outcome, never with its text.
func TestADeliveryRefusedBeforeRoutingIsStoredWithNoText(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	r.fake.SetScopes(append(slacktest.DefaultScopes, "channels:history")...)
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	if _, err := r.fake.SendMessage(slacktest.UserMessage{Channel: shopChan, User: slackKai, Text: "not for the bot"}); err != nil {
		t.Fatal(err)
	}
	r.mention(slacktest.Mention{Channel: shopChan, User: slacktest.BotUserID, Text: "my own line"})
	r.waitAcks(2)
	if n := r.count("SELECT count(*) FROM inbound_events WHERE body IS NULL AND outcome LIKE 'ignored: %'"); n != 2 {
		t.Errorf("%d deliveries set aside with no text, want both, before any pass", n)
	}
	if n := r.count("SELECT count(*) FROM inbound_events"); n != 2 {
		t.Errorf("%d deliveries stored, want each once by its key", n)
	}
}
