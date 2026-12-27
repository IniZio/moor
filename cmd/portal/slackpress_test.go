package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// whispers are the notes only one person saw, with their timestamps dropped.
func (h *proposalRig) whispers() []slacktest.Ephemeral {
	got := h.r.fake.Ephemerals()
	for i := range got {
		got[i].TS = ""
	}
	return got
}

// unchanged fails the test unless ask is still open, the settings still v1, and the card never edited.
func (h *proposalRig) unchanged(t *testing.T, ask domain.Ask, card slacktest.Message) {
	t.Helper()
	after, _ := h.r.fake.Message(card.Channel, card.TS)
	if got := h.ask(t, ask.ID); got.Answered || h.specText(t) != specV1 || after.Edits != 0 {
		t.Errorf("ask %+v, spec %q, card edited %d times, want nothing changed", got, h.specText(t), after.Edits)
	}
}

func TestAPressByAnUnmatchedSlackUserChangesNothingAndWhispers(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	h.r.fake.AddUser(slacktest.User{ID: "U0ZED", Name: "zed", DisplayName: "Zed"})
	h.r.fake.AddUser(slacktest.User{ID: "U0LEE", Name: "lee", DisplayName: "Lee", Email: "lee@example.com"})
	h.pt.cards.known = func(_ context.Context, p domain.Person) (bool, error) { return p == kaiPerson, nil }
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.press(t, "U0ZED", card, valueOf(h.task, ask, "Apply"))
	h.press(t, "U0LEE", card, valueOf(h.task, ask, "Apply"))
	want := []slacktest.Ephemeral{
		{Channel: shopChan, User: "U0ZED", ThreadTS: h.root, Text: domain.SaidNotMember},
		{Channel: shopChan, User: "U0LEE", ThreadTS: h.root, Text: domain.SaidNotMember},
	}
	if got := h.whispers(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("whispers %+v, want %+v", got, want)
	}
	h.unchanged(t, ask, card)
}

func TestAPressNamingAnotherTasksAskOrOnAnotherMessageChangesNothing(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	root := h.r.mentionAndPass(h.p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: "fix the footer"})
	th, _ := h.p.thread(t, shopChan+"/"+root.TS)
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "build-2"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := h.p.tasks.Report(context.Background(), th.Task, rep); err != nil {
			t.Fatal(err)
		}
	}
	other := h.a.proposedSpec(string(th.Task), "Allow cdn.example.com", specV1+"  - cdn.example.com\n")
	h.pt.cards.wait()
	h.press(t, slackKai, card, valueOf(th.Task, other, "Apply"))
	status := h.r.bots()[0]
	h.press(t, slackKai, status, valueOf(h.task, ask, "Apply"))
	h.unchanged(t, ask, card)
	if got, _ := h.a.store().Asks(context.Background(), th.Task); len(got) != 1 || got[0].Answered {
		t.Errorf("the other task's asks %+v, want its proposal open", got)
	}
	if got := h.whispers(); len(got) != 0 {
		t.Errorf("whispers %+v, want none for a press on no card of its ask", got)
	}
}

func TestTwoPressesOnTwoReplicasAnswerOnceAndWhisperTheSecond(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	second := h.r.replica(nil)
	second.front.reader = h.pt.cards.pressing(second.front.reader)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.send(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	h.send(t, slackMei, card, valueOf(h.task, ask, "Drop"))
	var passes sync.WaitGroup
	for _, rep := range []*slackReplica{h.p, second, h.p, second} {
		passes.Go(rep.pass)
	}
	passes.Wait()
	h.pt.cards.wait()
	got := h.ask(t, ask.ID)
	loser := map[string]string{"Apply": slackMei, "Drop": slackKai}[got.Answer]
	whispers := h.whispers()
	t.Logf("answer %q by %q, whispers %+v", got.Answer, got.By, whispers)
	if loser == "" || len(whispers) != 1 || whispers[0].User != loser || !strings.HasPrefix(whispers[0].Text, "Answered already") {
		t.Fatalf("answer %+v, whispers %+v, want one answer and the other presser told it was answered", got, whispers)
	}
	if applied := h.specText(t) == specFonts; applied != (got.Answer == "Apply") {
		t.Errorf("spec %q after answer %q", h.specText(t), got.Answer)
	}
	after, _ := h.r.fake.Message(shopChan, card.TS)
	if text, buttons := sectionOf(t, after); len(buttons) != 0 || !strings.Contains(text, " by "+string(got.By)) {
		t.Errorf("card %q %+v, want who decided and no button", text, buttons)
	}
}

func TestAProposalAnsweredInThePortalLosesItsButtons(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.a.answerSpec(string(h.task), ask, "Apply").has(t, 200, "\"answer\":\"Apply\"")
	h.pt.cards.wait()
	after, _ := h.r.fake.Message(shopChan, card.TS)
	text, buttons := sectionOf(t, after)
	if want := "*Proposal* · Applied by Mia\nAllow fonts.example.com"; text != want || len(buttons) != 0 {
		t.Errorf("card %q %+v, want %q and no button", text, buttons, want)
	}
}

func TestAPressOnAStaleProposalWhispersThePagesWordsAndShowsTheCardAgain(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask, card := h.propose(t, fontsWhy, specFonts)
	h.a.saveSpec(slackWeb, 1, specV1+"# moved on\n")
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	const words = "The repository settings changed first, so nothing was applied."
	want := slacktest.Ephemeral{Channel: shopChan, User: slackKai, ThreadTS: h.root, Text: words}
	if got := h.whispers(); len(got) != 1 || got[0] != want {
		t.Errorf("whispers %+v, want %+v", got, want)
	}
	after, _ := h.r.fake.Message(shopChan, card.TS)
	if text, buttons := sectionOf(t, after); text != "*Proposal* · "+words+"\nAllow fonts.example.com" || len(buttons) != 0 {
		t.Errorf("card %q %+v, want the stale line and no button", text, buttons)
	}
}
