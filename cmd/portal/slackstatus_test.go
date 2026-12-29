package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
)

// cardRig is a rig whose replicas show what a route decided, and whose prompt starts may read and push.
func cardRig(t *testing.T) *slackRig {
	t.Helper()
	r := newSlackRig(t)
	r.cards = true
	r.grants = []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}}}
	return r
}

// linkedReplica is a replica with its socket open, whose passes the test runs.
func linkedReplica(t *testing.T, r *slackRig) *slackReplica {
	t.Helper()
	p := r.replica(nil)
	p.linked(t)
	if !r.fake.WaitConnections(1, 5*time.Second) {
		t.Fatal("no link")
	}
	return p
}

// bots are the messages the bot posted, oldest first.
func (r *slackRig) bots() []slacktest.Message {
	var out []slacktest.Message
	for _, m := range r.fake.Messages() {
		if m.BotID != "" {
			out = append(out, m)
		}
	}
	return out
}

func (r *slackRig) posts() int   { return r.fake.Count("chat.postMessage") }
func (r *slackRig) updates() int { return r.fake.Count("chat.update") }

// mentionAndPass has a person mention the bot and the replica read it, once the socket acked it.
func (r *slackRig) mentionAndPass(p *slackReplica, m slacktest.Mention) slacktest.Sent {
	r.t.Helper()
	n := len(r.fake.Acks()) + 1
	sent := r.mention(m)
	r.waitAcks(n)
	p.pass()
	return sent
}

func statusLine(word string, id domain.TaskID) string {
	return "*shop-web* · Fix the login copy · " + word + " · <https://moor.test/tasks/" + string(id) + "|Open in moor>"
}

func TestAStartPostsOneStatusInItsThreadAndKeepsItsTimestamp(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, shopChan+"/"+root.TS)
	posted := r.bots()
	want := watched("*shop-web* · Fix the login copy · Waiting for a free machine slot · runs on Kai's key · may read and push · <https://moor.test/tasks/"+string(th.Task)+"|Open in moor>", th.Task)
	if len(posted) != 1 || posted[0].ThreadTS != root.TS || posted[0].Text != want || posted[0].Channel != shopChan {
		t.Fatalf("posted %+v, want one status in the thread saying %q", posted, want)
	}
	if got, err := p.db.ThreadStatus(context.Background(), domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + shopChan + "/" + root.TS}); err != nil || got != posted[0].TS {
		t.Errorf("status_ref %q %v, want the timestamp %s", got, err, posted[0].TS)
	}
}

func TestADuplicateDeliveryLeavesOneStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvONCE"})
	r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvONCE"})
	t.Logf("one event delivered twice: %d tasks, %d chat.postMessage, %d chat.update", r.count("SELECT count(*) FROM tasks"), r.posts(), r.updates())
	if r.count("SELECT count(*) FROM tasks") != 1 || r.posts() != 1 || r.updates() != 0 {
		t.Errorf("%d tasks, %d posts, %d updates, want one task, one status and no edit", r.count("SELECT count(*) FROM tasks"), r.posts(), r.updates())
	}
}

func TestTheSameDeliveryOnTwoReplicasLeavesOneStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	at := newRace("reclaim")
	a, b := r.replica(at.side("", true)), r.replica(at.side("", false))
	a.linked(t)
	b.linked(t)
	if !r.fake.WaitConnections(2, 5*time.Second) {
		t.Fatal("want two links, one per replica")
	}
	sent := r.mention(slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine, EventID: "EvTWICE"})
	if err := r.fake.Redeliver(sent.EnvelopeID); err != nil {
		t.Fatal(err)
	}
	r.waitAcks(2)
	both(a, b)
	t.Logf("one event on two replicas: %d tasks, %d chat.postMessage, %d chat.update", r.count("SELECT count(*) FROM tasks"), r.posts(), r.updates())
	if r.count("SELECT count(*) FROM tasks") != 1 || r.posts() != 1 {
		t.Errorf("%d tasks, %d status posts, want one of each", r.count("SELECT count(*) FROM tasks"), r.posts())
	}
}

// Two replicas that both show the start of one thread, as a redelivery or a second pass may, post once between them.
func TestTwoReplicasShowingOneStartPostOnce(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	first := linkedReplica(t, r)
	root := r.mentionAndPass(first, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	r.cards = true
	a, b := r.replica(nil), r.replica(nil)
	th, _ := first.thread(t, shopChan+"/"+root.TS)
	started := domain.Card{Kind: domain.CardStatus, Thread: domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + shopChan + "/" + root.TS}, Task: th.Task, Starter: "Kai"}
	var wg sync.WaitGroup
	wg.Go(func() { a.status.Show(context.Background(), started) })
	wg.Go(func() { b.status.Show(context.Background(), started) })
	wg.Wait()
	a.status.wait()
	b.status.wait()
	if r.posts() != 1 {
		t.Errorf("%d status posts, want one between the two replicas", r.posts())
	}
}

// crashKeep is a store that goes down before it keeps the timestamp of a message just posted.
type crashKeep struct{ statusStore }

func (crashKeep) KeepStatus(context.Context, domain.ThreadKey, string) (bool, error) {
	return false, errors.New("the portal went down")
}

// A portal that went down between the post and the store of its timestamp leaves the one message, and nothing posts it
// again or can edit it: the end of the task finds no timestamp and says nothing more.
func TestARestartBetweenThePostAndTheStoreLeavesOneStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.statusWrap = func(s statusStore) statusStore { return crashKeep{s} }
	crashed := linkedReplica(t, r)
	root := r.mentionAndPass(crashed, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := crashed.thread(t, shopChan+"/"+root.TS)
	key := domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + shopChan + "/" + root.TS}
	if got, _ := crashed.db.ThreadStatus(context.Background(), key); r.posts() != 1 || got != domain.StatusPosting {
		t.Fatalf("%d posts, status_ref %q, want the post made and its timestamp lost", r.posts(), got)
	}
	r.statusWrap = nil
	next := r.replica(nil)
	next.status.Show(context.Background(), domain.Card{Kind: domain.CardStatus, Thread: key, Task: th.Task, Starter: "Kai"})
	next.status.wait()
	ctx := context.Background()
	if _, err := next.tasks.Cancel(ctx, th.Task); err != nil {
		t.Fatal(err)
	}
	next.ends.wait()
	t.Logf("a restart between post and store, then the start shown again and the task cancelled: %d chat.postMessage, %d chat.update", r.posts(), r.updates())
	if r.posts() != 1 || r.updates() != 0 {
		t.Errorf("%d posts and %d edits after the restart, want the one message and no more", r.posts(), r.updates())
	}
}

// A post Slack refused is given back, so the next mention in the thread shows the card, and a post that may have been made is not.
func TestAPostSlackRefusedIsTriedAgainByTheNextMention(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.fake.FailOnce("chat.postMessage", "channel_not_found")
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	key := domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + bothChan + "/" + root.TS}
	if got, _ := p.db.ThreadStatus(context.Background(), key); got != "" || len(r.bots()) != 0 {
		t.Fatalf("status_ref %q, %d messages, want the refused post given back", got, len(r.bots()))
	}
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "again", ThreadTS: root.TS})
	if len(r.bots()) != 1 {
		t.Errorf("%d messages after the second mention, want the card", len(r.bots()))
	}
}

func TestAPostThatFailedOnTheWayIsNotRepeated(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.fake.FailOnce("chat.postMessage", "internal_error")
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "again", ThreadTS: root.TS})
	if r.posts() != 1 {
		t.Errorf("%d post calls, want the one that failed and no repeat, since it may have been made", r.posts())
	}
}

type button struct{ ActionID, Value, Label string }

// buttonsOf lists the buttons of a message and its hints.
func buttonsOf(t *testing.T, m slacktest.Message) ([]button, []string, bool) {
	t.Helper()
	var blocks []struct {
		Type     string `json:"type"`
		Elements []struct {
			Type     string `json:"type"`
			ActionID string `json:"action_id"`
			Value    string `json:"value"`
			Text     struct {
				Text string `json:"text"`
			} `json:"text"`
		} `json:"elements"`
	}
	if err := json.Unmarshal([]byte(m.Blocks), &blocks); err != nil {
		t.Fatalf("blocks %q: %v", m.Blocks, err)
	}
	var buttons []button
	var hints []string
	for _, b := range blocks {
		for _, e := range b.Elements {
			switch {
			case e.Type == "button":
				buttons = append(buttons, button{e.ActionID, e.Value, e.Text.Text})
			case b.Type == "context":
				hints = append(hints, e.Text.Text)
			}
		}
	}
	return buttons, hints, strings.Contains(m.Blocks, `"actions"`)
}

// asked is a waiting thread of Kai's in #both, and the card moor posted in it.
func asked(t *testing.T, r *slackRig, p *slackReplica) (slacktest.Sent, slacktest.Message) {
	t.Helper()
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	cards := r.bots()
	if len(cards) != 1 || cards[0].ThreadTS != root.TS {
		t.Fatalf("posted %+v, want one card in the thread", cards)
	}
	return root, cards[0]
}

// pressCard has a person press the button of the card that picks repo, as Slack sends it.
func (r *slackRig) pressCard(user string, card slacktest.Message, repo domain.Repo) {
	r.t.Helper()
	buttons, _, _ := buttonsOf(r.t, card)
	i := 0
	for ; i < len(buttons) && buttons[i].Value != repo.String(); i++ {
	}
	if i == len(buttons) {
		r.t.Fatalf("no button for %s among %+v", repo, buttons)
	}
	n := len(r.fake.Acks()) + 1
	if _, err := r.fake.PressButton(slacktest.Press{User: user, Channel: card.Channel, MessageTS: card.TS, ActionID: buttons[i].ActionID, Value: buttons[i].Value}); err != nil {
		r.t.Fatal(err)
	}
	r.waitAcks(n)
}

func TestACardOffersTheChannelsRepositoriesAndAPressStartsAndTurnsItIntoTheStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root, card := asked(t, r, p)
	buttons, hints, _ := buttonsOf(t, card)
	if len(buttons) != 2 || buttons[0].Value != slackAPI.String() || buttons[1].Value != slackDocs.String() || len(hints) != 0 {
		t.Fatalf("card %+v %v, want a button for each of the channel's two repositories and no hint", buttons, hints)
	}
	r.pressCard(slackKai, card, slackAPI)
	p.pass()
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	after, _ := r.fake.Message(bothChan, card.TS)
	_, _, anyButton := buttonsOf(t, after)
	want := watched("*shop-api* · Fix the login copy · Waiting for a free machine slot · runs on Kai's key · may read and push · <https://moor.test/tasks/"+string(th.Task)+"|Open in moor>", th.Task)
	if r.count("SELECT count(*) FROM tasks") != 1 || r.posts() != 1 || r.updates() != 1 || anyButton || after.Text != want {
		t.Errorf("%d posts, %d edits, buttons left %v, text %q, want the one card edited into %q", r.posts(), r.updates(), anyButton, after.Text, want)
	}
	if got, _ := p.db.ThreadStatus(context.Background(), domain.ThreadKey{Surface: "slack", Ref: slacktest.Team + "/" + bothChan + "/" + root.TS}); got != card.TS {
		t.Errorf("status_ref %q, want the card's timestamp %s, which the status took over", got, card.TS)
	}
}

func TestAnotherPersonsPressGetsTheDesignsSentenceAloneAndChangesNothing(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root, card := asked(t, r, p)
	r.pressCard(slackMei, card, slackAPI)
	p.pass()
	want := []slacktest.Ephemeral{{Channel: bothChan, User: slackMei, ThreadTS: root.TS, Text: "Only Kai can pick: the task runs on Kai's key."}}
	got := r.fake.Ephemerals()
	t.Logf("Mei presses Kai's card: ephemerals %+v, %d chat.postMessage, %d chat.update", got, r.posts(), r.updates())
	for i := range got {
		got[i].TS = ""
	}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("notes %+v, want %+v", got, want)
	}
	after, _ := r.fake.Message(bothChan, card.TS)
	if _, _, buttons := buttonsOf(t, after); !buttons || r.posts() != 1 || r.updates() != 0 || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Errorf("%d posts, %d edits, buttons %v, want the card as it was and no task", r.posts(), r.updates(), buttons)
	}
}

func TestAnotherPersonsMentionInAWaitingThreadGetsTheSameNoteAlone(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root, _ := asked(t, r, p)
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackMei, Text: "shop-api please", ThreadTS: root.TS})
	es := r.fake.Ephemerals()
	if len(es) != 1 || es[0].User != slackMei || es[0].ThreadTS != root.TS || es[0].Text != "Only Kai can pick: the task runs on Kai's key." || r.posts() != 1 {
		t.Errorf("notes %+v, posts %d, want the sentence to Mei alone and nothing posted", es, r.posts())
	}
}

func TestAGuestsPressIsAnsweredToTheGuestAlone(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.fake.AddUser(slacktest.User{ID: "U0GST", Name: "gus", DisplayName: "Gus", Email: "gus@example.com", Guest: true})
	p := linkedReplica(t, r)
	_, card := asked(t, r, p)
	r.pressCard("U0GST", card, slackAPI)
	p.pass()
	es := r.fake.Ephemerals()
	if len(es) != 1 || es[0].User != "U0GST" || es[0].Text != domain.SaidNotMember || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Errorf("notes %+v, want the member sentence to the guest alone and no task", es)
	}
}

func TestAStartMoorRefusesIsToldToThePresserAloneAndTheCardStays(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	_, card := asked(t, r, p)
	r.setKey(kaiPerson, false)
	r.pressCard(slackKai, card, slackAPI)
	p.pass()
	es := r.fake.Ephemerals()
	want := "Not started: " + domain.DefaultHarness + " needs your own key. Add it in moor: <https://moor.test/settings/keys?set=" + domain.DefaultHarness + ">."
	if len(es) != 1 || es[0].User != slackKai || es[0].Text != want {
		t.Fatalf("notes %+v, want %q to Kai alone", es, want)
	}
	after, _ := r.fake.Message(bothChan, card.TS)
	if _, _, buttons := buttonsOf(t, after); !buttons || r.updates() != 0 {
		t.Errorf("buttons %v, edits %d, want the card left to press again once the key is added", buttons, r.updates())
	}
}

func TestAnotherMentionInAWaitingThreadPostsNoSecondCard(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root, _ := asked(t, r, p)
	r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "hello?", ThreadTS: root.TS})
	if r.posts() != 1 {
		t.Errorf("%d posts, want the one card", r.posts())
	}
}

// A channel no repository names offers every repository the organisation allows and says how to name the channel.
func TestAChannelNoRepositoryNamesOffersEveryRepositoryAndTheHint(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	r.mentionAndPass(p, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	posted := r.bots()
	if len(posted) != 1 {
		t.Fatalf("posted %+v, want one card", posted)
	}
	buttons, hints, _ := buttonsOf(t, posted[0])
	if len(buttons) != 3 || len(hints) != 1 || hints[0] != "Or add `slack: #this-channel` to a repository's settings." {
		t.Errorf("buttons %+v, hints %v, want the three allowed repositories and the design's sentence", buttons, hints)
	}
}

// What the first word names starts at once, with no card, and its status is the first and only message.
func TestAMentionThatNamesTheRepositoryPostsOnlyTheStatus(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: "shop-docs " + slackLine})
	th, _ := p.thread(t, bothChan+"/"+root.TS)
	posted := r.bots()
	if len(posted) != 1 || !strings.HasPrefix(posted[0].Text, "*shop-docs* · Fix the login copy · Waiting for a free machine slot · runs on Kai's key") || th.Task == "" {
		t.Errorf("posted %+v, thread %+v, want the status alone", posted, th)
	}
}

// statusOf is a replica's cards when the rig shows them, and nil cards when it does not.
// lineFor is what a replica's route calls once it changed a task's line, as the portal wires it, none without cards.
func lineFor(db *store.Store, status *slackStatus) func(context.Context, domain.Task) {
	if status == nil {
		return nil
	}
	return slackLines(db, status)
}

func (r *slackRig) statusOf(db *store.Store, allowed func(context.Context) ([]domain.Repo, error)) (inbound.Cards, *slackStatus) {
	if !r.cards {
		return nil, nil
	}
	var statuses statusStore = db
	if r.statusWrap != nil {
		statuses = r.statusWrap(statuses)
	}
	status := newSlackStatus(statusSetup{
		api: r.fake.API(), botToken: func(context.Context) (string, error) { return slacktest.BotToken, nil },
		store: statuses, allowed: allowed, publicURL: slackPublic, byEmail: !r.notByEmail,
	})
	return status, status
}
