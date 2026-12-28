package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// setupAsk has the thread's agent propose the setup of repo by edit through the propose tool and waits for its card.
func (h *proposalRig) setupAsk(t *testing.T, repo domain.Repo, value string) (domain.Ask, string) {
	t.Helper()
	text, isErr := h.a.propose(string(h.task), map[string]any{"why": "Change the setup\n\nThe build needs it.", "repository": repo.Path, "edits": setupEdits(value)})
	h.pt.cards.wait()
	list, err := h.a.store().Asks(context.Background(), h.task)
	if err != nil || isErr || len(list) != 2 || list[1].Spec == nil || !list[1].Spec.SetsUp() || list[1].Spec.Repo != repo {
		t.Fatalf("propose: error %v %q, asks %+v %v, want the link and one setup edit of %s", isErr, text, list, err, repo)
	}
	return list[1], text
}

// Kai links shop-web from the thread's card, then the agent proposes its setup: the card names the repository, shows the
// one setup line as a diff, and has Apply and Drop; Apply by Kai saves one version that changes that line alone, the
// card is edited to the answer, and the agent is owed the sentence once.
func TestTheSlackCardOfASetupEditNamesTheRepositoryAndShowsTheSetupLine(t *testing.T) {
	t.Parallel()
	h := linkCardRig(t, quietChan)
	link, linkCard := h.link(t, slackWeb)
	h.press(t, slackKai, linkCard, valueOf(h.task, link, "Apply"))
	linked, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil || linked.N != 1 {
		t.Fatalf("the link: v%d %v", linked.N, err)
	}
	ask, said := h.setupAsk(t, slackWeb, "make test")
	card := h.cardOf(t, ask)
	text, buttons := sectionOf(t, card)
	t.Logf("tool: %q", said)
	t.Logf("card: %q buttons %+v", text, buttons)
	if !strings.Contains(text, "in the settings of "+slackWeb.String()) || !strings.Contains(text, "+ setup: make test") || strings.Count(text, "\n+") != 1 ||
		len(buttons) != 2 || buttons[0].Label != "Apply" || buttons[1].Label != "Drop" {
		t.Fatalf("card %q %+v, want the repository, the one line + setup: make test, Apply and Drop", text, buttons)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if want := linked.Text + "setup: make test\n"; err != nil || v.N != 2 || v.Text != want {
		t.Fatalf("shop-web settings v%d %q %v, want v2 %q", v.N, v.Text, err, want)
	}
	got := h.ask(t, ask.ID)
	if got.Answer != "Apply" || got.By != kaiPerson || got.Decision != "Applied: v2 of the settings of "+slackWeb.String()+" is saved. It changes the setup key. Preparing did not start: No machine is online to build on." || got.Delivery == domain.AnswerInCall {
		t.Errorf("ask %+v, want Kai's Apply and the sentence owed to the agent", got)
	}
	after, _ := h.r.fake.Message(quietChan, card.TS)
	afterText, afterButtons := sectionOf(t, after)
	t.Logf("card after: %q", afterText)
	if !strings.HasPrefix(afterText, "*Proposal* · Applied by kai@example.com\nChange the setup") || len(afterButtons) != 0 {
		t.Errorf("card after %q %+v, want the answer and no button", afterText, afterButtons)
	}
}
