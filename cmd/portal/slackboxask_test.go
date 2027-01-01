package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	boxFonts    = "permissions:\n  hosts:\n    - fonts.example.com\n"
	boxFontsWhy = "Allow fonts.example.com in the Box\n\nThe build fetches its fonts there."
)

// proposesBox has the thread's task's agent propose lines for its Box that give more access, and waits for the card.
func (h *proposalRig) proposesBox(t *testing.T, id domain.TaskID) domain.Ask {
	t.Helper()
	if text, isErr := h.a.propose(string(id), map[string]any{"why": boxFontsWhy, "target": "box", "text": boxFonts}); isErr {
		t.Fatalf("the Box proposal was refused: %s", text)
	}
	h.pt.cards.wait()
	list, err := h.a.store().Asks(context.Background(), id)
	if err != nil || len(list) != 1 || list[0].Spec == nil || list[0].Spec.Kind() != domain.BoxKind {
		t.Fatalf("task %s holds asks %+v, %v, want one Box ask", id, list, err)
	}
	return list[0]
}

func (h *proposalRig) boxText(t *testing.T) string {
	t.Helper()
	v, err := h.a.store().LatestTaskSpec(context.Background(), domain.BoxSpecFile(h.task))
	if err != nil {
		return ""
	}
	return v.Text
}

func TestABoxAskInASlackThreadShowsACardItsMakerCanApply(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask := h.proposesBox(t, h.task)
	card := h.cardOf(t, ask)
	text, buttons := sectionOf(t, card)
	t.Logf("card as the fake Slack received it: %q buttons %+v", text, buttons)
	names := "It gives the Box of task " + string(h.task) + " more access, so only kai@example.com, who made it, applies it."
	if !strings.Contains(text, "+     - fonts.example.com") || !strings.HasSuffix(text, names) || len(buttons) != 2 {
		t.Fatalf("card %q %+v, want the added host, %q and Apply and Drop", text, buttons, names)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	after, _ := h.r.fake.Message(shopChan, card.TS)
	text, buttons = sectionOf(t, after)
	if got := h.ask(t, ask.ID); got.Answer != "Apply" || got.By != kaiPerson || h.boxText(t) != boxFonts {
		t.Fatalf("ask %+v, lines %q, want the maker's Apply saved", got, h.boxText(t))
	}
	if want := "*Proposal* · Applied by kai@example.com\nAllow fonts.example.com in the Box"; text != want || len(buttons) != 0 {
		t.Errorf("card %q %+v, want %q with no button", text, buttons, want)
	}
}

func TestAPressBySomeoneOtherThanTheBoxsMakerChangesNothingAndSaysWhoMay(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask := h.proposesBox(t, h.task)
	card := h.cardOf(t, ask)
	for _, answer := range []string{"Apply", "Drop"} {
		h.press(t, slackMei, card, valueOf(h.task, ask, answer))
	}
	whispers := h.whispers()
	t.Logf("whispers %+v", whispers)
	for _, w := range whispers {
		if w.User != slackMei || !strings.Contains(w.Text, domain.ErrNotBoxOwner.Error()) {
			t.Errorf("whisper %+v, want Mei told only the Box's maker may", w)
		}
	}
	after, _ := h.r.fake.Message(card.Channel, card.TS)
	if got := h.ask(t, ask.ID); len(whispers) != 2 || got.Answered || h.boxText(t) != "" || after.Edits != 0 {
		t.Errorf("ask %+v, lines %q, card edited %d times, want nothing changed", got, h.boxText(t), after.Edits)
	}
}

func TestABoxAskThatWentStaleReadsSoOnItsCard(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	ask := h.proposesBox(t, h.task)
	card := h.cardOf(t, ask)
	moved := "permissions:\n  hosts:\n    - docs.example.org\n"
	if _, err := h.a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: domain.BoxSpecFile(h.task), Text: moved, By: kaiPerson, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	const words = "The Box's lines changed first, so nothing was applied."
	if got := h.whispers(); len(got) != 1 || got[0].Text != words {
		t.Errorf("whispers %+v, want %q", got, words)
	}
	after, _ := h.r.fake.Message(shopChan, card.TS)
	if text, buttons := sectionOf(t, after); text != "*Proposal* · "+words+"\nAllow fonts.example.com in the Box" || len(buttons) != 0 || h.boxText(t) != moved {
		t.Errorf("card %q %+v, lines %q, want the stale line, no button and the lines kept", text, buttons, h.boxText(t))
	}
}

func TestABoxAskOfATaskOutsideAThreadPostsNoCard(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t)
	h.a.seed(seeded("77", 1, domain.Running, "Mia"))
	before := len(h.r.fake.Calls())
	h.proposesBox(t, "77")
	if calls := h.r.fake.Calls()[before:]; len(calls) != 0 {
		t.Errorf("Slack calls %+v, want none for a task with no thread", calls)
	}
}
