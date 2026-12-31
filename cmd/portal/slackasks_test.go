package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/web"
)

const (
	fontsWhy  = "Allow fonts.example.com\n\nThe build fetches its fonts there and got a 403."
	fontsCard = "*Proposal from the agent:*\nAllow fonts.example.com\nThe build fetches its fonts there and got a 403.\n" +
		"```\n  hosts:\n    - download.redis.io\n+   - fonts.example.com\n```"
)

// proposalRig is a task Kai started in #shop, a portal that shows its proposals in the task's thread, and the replica
// whose passes read the presses of their buttons.
type proposalRig struct {
	r    *slackRig
	p    *slackReplica
	pt   *portal
	a    *app
	task domain.TaskID
	root string
}

func newProposalRig(t *testing.T, opts ...func(*config)) *proposalRig {
	t.Helper()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, shopChan+"/"+root.TS)
	key, _ := base64.StdEncoding.DecodeString(testKeyB64)
	cfg := config{listen: "127.0.0.1:0", database: r.dsn, userHeader: userHeader, orgName: "example-org", secretKey: key, publicURL: slackPublic, notifyEvery: time.Hour}
	for _, opt := range opts {
		opt(&cfg)
	}
	pt, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pt.close)
	t.Cleanup(pt.cards.wait)
	pt.cards.poster.API = r.fake.API()
	pt.cards.poster.Token = func(context.Context) (string, error) { return slacktest.BotToken, nil }
	pt.cards.runner = nil
	pt.cards.known = knownBySignIn(signInOIDC)
	p.front.reader = pt.cards.pressing(p.front.reader)
	a := &app{t: t, handler: pt.handler, dsn: r.dsn, key: key, close: pt.close}
	a.saveSpec(slackWeb, 0, specV1)
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := p.tasks.Report(context.Background(), th.Task, rep); err != nil {
			t.Fatal(err)
		}
	}
	return &proposalRig{r: r, p: p, pt: pt, a: a, task: th.Task, root: root.TS}
}

// propose has the task's agent propose the whole repository settings text, and waits for its card.
func (h *proposalRig) propose(t *testing.T, why, text string) (domain.Ask, slacktest.Message) {
	t.Helper()
	ask := h.a.proposedSpec(string(h.task), why, text)
	h.pt.cards.wait()
	return ask, h.cardOf(t, ask)
}

// cardOf is the message the bot keeps for ask, found by its text.
func (h *proposalRig) cardOf(t *testing.T, ask domain.Ask) slacktest.Message {
	t.Helper()
	title, _, _ := strings.Cut(ask.Text, "\n")
	var found []slacktest.Message
	for _, m := range h.r.bots() {
		if strings.HasPrefix(m.Text, "Proposal: "+slackEscape(title[:min(len(title), 15)])) {
			found = append(found, m)
		}
	}
	if len(found) != 1 || found[0].ThreadTS != h.root {
		t.Fatalf("cards %+v, want one in the task's thread", found)
	}
	return found[0]
}

func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// press has user press a button of card that carries value, and the replica read it.
func (h *proposalRig) press(t *testing.T, user string, card slacktest.Message, value string) {
	t.Helper()
	h.send(t, user, card, value)
	h.p.pass()
	h.pt.cards.wait()
}

func (h *proposalRig) send(t *testing.T, user string, card slacktest.Message, value string) {
	t.Helper()
	n := len(h.r.fake.Acks()) + 1
	if _, err := h.r.fake.PressButton(slacktest.Press{User: user, Channel: card.Channel, MessageTS: card.TS, ActionID: slack.DecideAction + ":x", BlockID: "decide", Value: value}); err != nil {
		t.Fatal(err)
	}
	h.r.waitAcks(n)
}

func valueOf(task domain.TaskID, ask domain.Ask, answer string) string {
	return string(task) + "/" + jsonInt(ask.ID) + "/" + answer
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// cardSection is one block of a card as Slack reads it.
type cardSection struct {
	Type string `json:"type"`
	Text struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Verbatim bool   `json:"verbatim"`
		Emoji    *bool  `json:"emoji"`
	} `json:"text"`
}

// plain tells whether the block is plain text that reads no emoji code.
func (b cardSection) plain() bool {
	return b.Text.Type == "plain_text" && b.Text.Emoji != nil && !*b.Text.Emoji
}

// sectionOf is the text of the card's sections, joined by line breaks, and its buttons. moor's own sections must be
// verbatim mrkdwn, and the agent's words, the second, plain text with no emoji code read.
func sectionOf(t *testing.T, m slacktest.Message) (string, []button) {
	t.Helper()
	var blocks []cardSection
	if err := json.Unmarshal([]byte(m.Blocks), &blocks); err != nil || len(blocks) < 2 {
		t.Fatalf("blocks %s (%v), want moor's section and the agent's words first", m.Blocks, err)
	}
	var texts []string
	for i, b := range blocks {
		if b.Type != "section" {
			continue
		}
		if (i == 1) != b.plain() || !b.plain() && (b.Text.Type != "mrkdwn" || !b.Text.Verbatim) {
			t.Fatalf("block %d of %s, want the agent's words alone in plain text and moor's sections verbatim", i, m.Blocks)
		}
		texts = append(texts, b.Text.Text)
	}
	buttons, _, _ := buttonsOf(t, m)
	return strings.Join(texts, "\n"), buttons
}

func (h *proposalRig) ask(t *testing.T, id int64) domain.Ask {
	t.Helper()
	list, err := h.a.store().Asks(context.Background(), h.task)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no ask %d", id)
	return domain.Ask{}
}

func (h *proposalRig) specText(t *testing.T) string {
	t.Helper()
	v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil {
		t.Fatal(err)
	}
	return v.Text
}

func TestAHostsProposalPostsOneCardWithTheExactDiffAndBothButtons(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	text, buttons := sectionOf(t, card)
	t.Logf("card as the fake Slack received it: %q buttons %+v", text, buttons)
	want := []button{{slack.DecideAction + ":apply", valueOf(h.task, ask, "Apply"), "Apply"}, {slack.DecideAction + ":drop", valueOf(h.task, ask, "Drop"), "Drop"}}
	if text != fontsCard || len(buttons) != 2 || buttons[0] != want[0] || buttons[1] != want[1] {
		t.Errorf("card %q %+v, want %q with %+v", text, buttons, fontsCard, want)
	}
	if again := h.a.proposedSpec(string(h.task), fontsWhy, specFonts); again.ID != ask.ID || h.r.posts() != 2 {
		t.Errorf("the same call again: ask %d, %d posts, want ask %d and the status and one card", again.ID, h.r.posts(), ask.ID)
	}
}

func TestApplyFromTheThreadSavesTheVersionTellsTheAgentAndEditsTheCard(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	got := h.ask(t, ask.ID)
	after, _ := h.r.fake.Message(shopChan, card.TS)
	text, buttons := sectionOf(t, after)
	t.Logf("after Apply: %q, ask answer %q by %q, decision %q, delivery %q", text, got.Answer, got.By, got.Decision, got.Delivery)
	if h.specText(t) != specFonts || got.Answer != "Apply" || got.By != kaiPerson || !strings.Contains(got.Decision, "Applied") || got.Delivery == domain.AnswerInCall {
		t.Fatalf("spec %q, ask %+v, want v2 saved and the decision owed to the agent as Kai's", h.specText(t), got)
	}
	if want := "*Proposal* · Applied by kai@example.com\nAllow fonts.example.com"; text != want || len(buttons) != 0 || h.r.posts() != 2 {
		t.Errorf("card %q %+v after %d posts, want %q with no button, edited in place", text, buttons, h.r.posts(), want)
	}
}

func TestDropFromTheThreadSavesNothingTellsTheAgentAndEditsTheCard(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.press(t, slackKai, card, valueOf(h.task, ask, "Drop"))
	got := h.ask(t, ask.ID)
	after, _ := h.r.fake.Message(shopChan, card.TS)
	text, buttons := sectionOf(t, after)
	if h.specText(t) != specV1 || got.Answer != "Drop" || got.By != kaiPerson || got.Decision == "" {
		t.Fatalf("spec %q, ask %+v, want v1 kept and the drop owed to the agent", h.specText(t), got)
	}
	if want := "*Proposal* · Dropped by kai@example.com\nAllow fonts.example.com"; text != want || len(buttons) != 0 {
		t.Errorf("card %q %+v, want %q with no button", text, buttons, want)
	}
}

func TestAnAppliedNewSecretSaysWhereItsValueIsSet(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	const added = specV1 + "secrets:\n  quay:\n    hosts: [quay.io]\n    send: {basic_user: \"oursky+bot\"}\n    allow: [\"GET /v2/**\"]\n"
	ask, card := h.propose(t, "Add the quay key", added)
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	after, _ := h.r.fake.Message(shopChan, card.TS)
	text, _ := sectionOf(t, after)
	want := "*Proposal* · Applied by kai@example.com\nAdd the quay key\nSet the value of quay in moor: <" + slackPublic + "/repositories/github.com/oursky/shop-web/keys|Keys>"
	if text != want {
		t.Errorf("card %q, want %q", text, want)
	}
}

func TestADiffOverTheBoundIsALinkAndAForgedPressIsRefused(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	long := specV1
	for i := range 120 {
		long += "  - host-" + jsonInt(int64(i)) + ".example.com\n"
	}
	ask, card := h.propose(t, "Allow many hosts", long)
	text, buttons := sectionOf(t, card)
	link := "*Proposal from the agent:*\nAllow many hosts\n<" + slackPublic + "/inbox?item=ask-" + jsonInt(ask.ID) + "|Open in moor to read and apply>"
	if text != link || len(buttons) != 0 {
		t.Fatalf("card %q %+v, want %q and no button", text, buttons, link)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	if got := h.ask(t, ask.ID); got.Answered || h.specText(t) != specV1 {
		t.Errorf("a forged Apply on a link card: ask %+v, spec %q, want nothing changed", got, h.specText(t))
	}
}

// refusing stands for the run page's reading of a proposal with a refusal or a third option, and answers as the page.
type refusing struct {
	proposalDecider
	refusal string
	options []string
}

func (r refusing) Proposal(ctx context.Context, t domain.Task, c domain.SpecChange) web.ProposalView {
	v := r.proposalDecider.Proposal(ctx, t, c)
	v.Refusal, v.Options = r.refusal, r.options
	return v
}

func TestAProposalWithARefusalOrAThirdOptionIsALink(t *testing.T) {
	t.Parallel()
	for _, c := range []refusing{{refusal: "This proposal cannot be applied: bad."}, {options: []string{"Apply", "Allow for prompts here", "Drop"}}} {
		h := newProposalRig(t)
		c.proposalDecider = h.pt.cards.decider
		h.pt.cards.decider = c
		ask, card := h.propose(t, fontsWhy, specFonts)
		text, buttons := sectionOf(t, card)
		if !strings.HasSuffix(text, "|Open in moor to read and apply>") || strings.Contains(text, "```") || len(buttons) != 0 {
			t.Errorf("%+v: card %q %+v, want the link and no button", c, text, buttons)
		}
		h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
		if got := h.ask(t, ask.ID); got.Answered {
			t.Errorf("%+v: a forged Apply answered %+v", c, got)
		}
	}
}

// showsAll reads every proposal as one the page could show whole, so only the card's own rule keeps a kind off it.
type showsAll struct{ proposalDecider }

func (showsAll) Proposal(context.Context, domain.Task, domain.SpecChange) web.ProposalView {
	return web.ProposalView{Diff: []domain.DiffLine{{Kind: domain.DiffAdded, Text: "x: 1"}}, Read: true}
}

func TestSettingsAndHomeProposalsAreALink(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	task, err := h.a.store().Load(context.Background(), h.task)
	if err != nil {
		t.Fatal(err)
	}
	h.pt.cards.decider = showsAll{h.pt.cards.decider}
	for _, ask := range []domain.Ask{
		{ID: 90, Kind: domain.AskPropose, Text: "Change the home", Branch: "moor/x", Change: "https://github.com/o/home/pull/1"},
		{ID: 91, Kind: domain.AskPropose, Text: "Change the settings", Spec: &domain.SpecChange{File: domain.SettingsDoc, Base: 1, Text: "x: 1\n"}},
	} {
		if card := h.pt.cards.card(context.Background(), task, ask); card.Buttons() || card.Decidable {
			t.Errorf("%s: card %+v offers buttons, want a link", ask.Text, card)
		}
	}
}

func TestAProposalsTextCannotPingForgeALinkOrCloseItsBlock(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	const evil = "<!channel> & <@U1> <https://evil.example|click> ```"
	_, card := h.propose(t, "Ping "+evil, specV1+"# "+evil+"\n")
	want := "*Proposal from the agent:*\nPing " + evil + "\n" +
		"```\n  hosts:\n    - download.redis.io\n+ # &lt;!channel&gt; &amp; &lt;@U1&gt; &lt;https://evil.example|click&gt; `\u200b`\u200b`\u200b\n```"
	text, _ := sectionOf(t, card)
	t.Logf("blocks the fake Slack received: %s", card.Blocks)
	if text != want {
		t.Errorf("section %q, want %q", text, want)
	}
}

func TestATaskWithNoThreadMakesNoSlackCall(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	h.a.seed(seeded("77", 1, domain.Running, "Mia"))
	before := len(h.r.fake.Calls())
	h.a.proposedSpec("77", fontsWhy, specFonts)
	h.pt.cards.wait()
	if calls := h.r.fake.Calls()[before:]; len(calls) != 0 {
		t.Errorf("Slack calls %+v, want none for a task with no thread", calls)
	}
}
