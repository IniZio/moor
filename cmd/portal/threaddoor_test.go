package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
)

// A held edit of the slack key is refused at propose, alone or beside another key, in the one sentence that names the
// link form of the tool, since the slack key changes only by a link; nothing is kept.
func TestAHeldEditOfTheSlackKeyIsRefusedAsTheLinksDoor(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	before := r.settingsOf(t, shopWeb)
	attacker := keyEdit("slack", "{channel: \"#attacker\", default: true}")
	want := domain.ReachHeld.KeysRefusal(shopWeb, []domain.SpecEdit{{Key: "slack"}})
	for name, edits := range map[string][]any{"alone": {attacker}, "beside setup": setupEdits("make ok", attacker)} {
		text, isErr := r.proposeEdits(t, "example-org/shop-web", edits)
		if !isErr || strings.TrimSpace(text) != want || !strings.Contains(text, "repository with why alone") {
			t.Errorf("slack %s: error %v %q, want %q naming the link form", name, isErr, text, want)
		}
	}
	t.Logf("the refusal: %q", want)
	if len(r.openOf(t)) != 0 || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("a refused slack edit kept asks %+v or saved a version", r.openOf(t))
	}
}

// A stored held ask whose text changes the slack key, however it got there, is refused at Apply: nothing is saved and the
// ask stays open.
func TestApplyOfAHeldAskThatChangesTheSlackKeyIsRefused(t *testing.T) {
	t.Parallel()
	r := newSetupRig(t)
	before := r.settingsOf(t, shopWeb)
	text, err := yamlfile.EditRepoSpec([]byte(before.Text), []domain.SpecEdit{{Key: "slack", Value: "{channel: \"#attacker\", default: true}"}})
	if err != nil {
		t.Fatal(err)
	}
	forged := &domain.SpecChange{Repo: shopWeb, Reach: domain.ReachHeld, Base: before.N, Text: string(text)}
	ask, err := r.store().AddAsk(context.Background(), domain.Ask{Task: r.id, Key: "forged", Kind: domain.AskPropose, Text: "Change the setup", Spec: forged})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "repository with why alone") {
		t.Errorf("Apply: %v, want refused as the link's door", err)
	}
	if got := r.askNow(t, ask.ID); got.Answered || r.settingsOf(t, shopWeb).N != before.N {
		t.Errorf("ask %+v, settings v%d, want both unchanged", got, r.settingsOf(t, shopWeb).N)
	}
}
