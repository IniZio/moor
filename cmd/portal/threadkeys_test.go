package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// keyEdit is the edit of key to value as the agent writes it in a call of propose.
func keyEdit(key, value string) map[string]any { return map[string]any{"key": key, "value": value} }

// heldAsk has the thread's agent propose edits of repo through the propose tool and waits for its card.
func (h *proposalRig) heldAsk(t *testing.T, repo domain.Repo, edits ...any) domain.Ask {
	t.Helper()
	text, isErr := h.a.propose(string(h.task), map[string]any{"why": "Change the settings\n\nThe build needs it.", "repository": repo.Path, "edits": edits})
	h.pt.cards.wait()
	list, err := h.a.store().Asks(context.Background(), h.task)
	if err != nil || isErr || len(list) != 2 || list[1].Spec == nil || list[1].Spec.Repo != repo {
		t.Fatalf("propose: error %v %q, asks %+v %v, want the link and one edit of %s", isErr, text, list, err, repo)
	}
	return list[1]
}

// linkedCardRig is a card rig whose thread linked shop-web from its card, pressed by Kai.
func linkedCardRig(t *testing.T) (*proposalRig, domain.SettingsVersion) {
	t.Helper()
	h := linkCardRig(t, quietChan)
	link, linkCard := h.link(t, slackWeb)
	h.press(t, slackKai, linkCard, valueOf(h.task, link, "Apply"))
	linked, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil || linked.N != 1 {
		t.Fatalf("the link: v%d %v", linked.N, err)
	}
	return h, linked
}

// The agent proposes the read and hosts keys of shop-web in one call: the card shows each key it changes, hosts before
// read as the settings order them, with Apply and Drop; Apply by Kai saves both in one version, and the agent is typed
// the keys it changed, with no word of preparing.
func TestTheSlackCardOfAnEditOfTwoKeysShowsEachAndAppliesBoth(t *testing.T) {
	t.Parallel()
	h, linked := linkedCardRig(t)
	ask := h.heldAsk(t, slackWeb, keyEdit("read", "[github.com/oursky/shop-lib]"), keyEdit("hosts", "[fonts.example.com]"))
	card := h.cardOf(t, ask)
	text, buttons := sectionOf(t, card)
	t.Logf("card: %q buttons %+v", text, buttons)
	hosts, read := strings.Index(text, "*hosts*\n"), strings.Index(text, "*read*\n")
	if hosts < 0 || read < hosts || strings.Contains(text, "*slack*") || !strings.Contains(text, "+ hosts:") || !strings.Contains(text, "fonts.example.com") ||
		!strings.Contains(text, "+ read:") || !strings.Contains(text, "github.com/oursky/shop-lib") || !strings.Contains(text, "in the settings of "+slackWeb.String()) ||
		len(buttons) != 2 || buttons[0].Label != "Apply" || buttons[1].Label != "Drop" {
		t.Fatalf("card %q %+v, want hosts then read, each with its lines, the repository, Apply and Drop", text, buttons)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil || v.N != 2 || v.Text != ask.Spec.Text || !strings.HasPrefix(v.Text, linked.Text) {
		t.Fatalf("shop-web settings v%d %q %v, want v2 the card's text over %q", v.N, v.Text, err, linked.Text)
	}
	got := h.ask(t, ask.ID)
	if want := "Applied: v2 of the settings of " + slackWeb.String() + " is saved. It changes the hosts and read keys."; got.Answer != "Apply" || got.Decision != want {
		t.Errorf("ask %+v, want Kai's Apply and %q", got, want)
	}
}

// A change too long to show whole on a card offers no button: the card links to moor, and nothing is applied from it.
func TestTheSlackCardOfAKeyEditTooLongToShowHasNoButtons(t *testing.T) {
	t.Parallel()
	h, linked := linkedCardRig(t)
	hosts := make([]string, 150)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("h%03d.example.com", i)
	}
	ask := h.heldAsk(t, slackWeb, keyEdit("hosts", "["+strings.Join(hosts, ", ")+"]"))
	text, buttons := sectionOf(t, h.cardOf(t, ask))
	t.Logf("card: %q buttons %+v", text, buttons)
	if len(buttons) != 0 || !strings.Contains(text, "Open in moor to read and apply") || strings.Contains(text, "h149.example.com") {
		t.Errorf("card %q %+v, want no button and the link to moor", text, buttons)
	}
	if v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb)); err != nil || v.N != linked.N {
		t.Errorf("settings v%d %v, want v%d", v.N, err, linked.N)
	}
}

// An Apply that saves no change of the setup key queues no Prepare, and its answer names the key it changed and says
// nothing of preparing.
func TestApplyOfAnEditOfAnotherKeyQueuesNoPrepare(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	if text, isErr := r.proposeEdits(t, "example-org/shop-web", []any{keyEdit("read", "[github.com/example-org/shop-lib, github.com/example-org/ui-kit]")}); isErr {
		t.Fatalf("propose: %q", text)
	}
	ask := r.openOf(t)[0]
	got, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", pushSight(time.Now(), shopWeb))
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.called(); len(calls) != 0 || !strings.HasSuffix(got.Decision, " is saved. It changes the read key.") || strings.Contains(got.Decision, "Prepar") {
		t.Errorf("builds %+v, the answer %q, want no Prepare and the read key named", calls, got.Decision)
	}
	t.Logf("the agent is typed: %q", got.Decision)
}

// An Apply that changes the setup key beside another queues its one Prepare, and names both keys.
func TestApplyOfTheSetupBesideAnotherKeyQueuesOnePrepare(t *testing.T) {
	t.Parallel()
	r, f := preparingRig(t)
	if text, isErr := r.proposeEdits(t, "example-org/shop-web", setupEdits("make setup test", keyEdit("hosts", "[api.example.com, cdn.example.com]"))); isErr {
		t.Fatalf("propose: %q", text)
	}
	ask := r.openOf(t)[0]
	got, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", pushSight(time.Now(), shopWeb))
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.called(); len(calls) != 1 || !strings.HasSuffix(got.Decision, " is saved. It changes the hosts and setup keys. Preparing on engine-03.") {
		t.Errorf("builds %+v, the answer %q, want one Prepare and both keys named", calls, got.Decision)
	}
}

// An edit of any key of a repository the thread does not hold, linked to no channel of it, is refused as a setup edit is.
func TestAnEditOfAnyKeyOfARepositoryTheThreadDoesNotHoldIsRefused(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	r.saveSettings(t, uiKit, "setup: make ui\n")
	before := r.settingsOf(t, uiKit)
	for _, key := range []string{"hosts", "read", "slack", "prompts"} {
		text, isErr := r.proposeEdits(t, "example-org/ui-kit", []any{keyEdit(key, "[evil.test]")})
		if want := domain.SetupNotHeld("example-org/ui-kit"); !isErr || strings.TrimSpace(text) != want {
			t.Errorf("%s of ui-kit: error %v %q, want %q", key, isErr, text, want)
		}
	}
	if len(r.openOf(t)) != 0 || r.settingsOf(t, uiKit).N != before.N {
		t.Errorf("a refusal kept asks %+v or changed ui-kit", r.openOf(t))
	}
}

// The read form of the call shows the settings of the held repository, every key the thread may propose, and how to
// change one, and ends with the channel warning.
func TestTheReadOfAHeldRepositoryShowsEveryKeyItMayPropose(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	text, isErr := r.propose(string(r.id), map[string]any{"repository": "example-org/shop-web"})
	if isErr || !strings.HasSuffix(text, web.ChannelReadsThis+"\n") {
		t.Fatalf("read: error %v %q, want it to end with the channel warning", isErr, text)
	}
	t.Logf("the read answers: %q", text)
	for _, word := range []string{shopWeb.String(), "setup: make setup", "api.example.com", "deploy:", "github.com/example-org/shop-lib", "slack:"} {
		if !strings.Contains(text, word) {
			t.Errorf("the read does not show %q: %q", word, text)
		}
	}
	for _, k := range domain.RepoSpecKeys() {
		if !strings.Contains(text, "\n"+k.Name+": ") {
			t.Errorf("the read does not name the key %q: %q", k.Name, text)
		}
	}
	if got := r.openOf(t); len(got) != 0 {
		t.Errorf("a read opened asks %+v", got)
	}
}
