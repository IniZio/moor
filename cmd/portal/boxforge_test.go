package main

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const (
	boxShopRead = "permissions:\n  forge:\n    example-org/shop-web: [read]\n"
	boxShopPush = "permissions:\n  forge:\n    example-org/shop-web: [read, push]\n"
)

func pushesTo(p wire.Policy, path string) bool {
	return slices.ContainsFunc(p.Pushes, func(t wire.PushTarget) bool { return t.Path == path })
}

func (h heldRig) tokenContents(t *testing.T) string {
	t.Helper()
	h.github(h.b.Key, h.box).has(t, http.StatusOK)
	_, perms := h.lastToken(t)
	return perms["contents"]
}

func TestABoxsLinesGiveItsTaskAGitHubGrantItsRepositorysSettingsDoNot(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxShopPush)
	if p := h.policyOf(t, h.b.Key, h.box); p.NoOwnPush {
		t.Errorf("the task working in the Box is served no push on its repository: %+v", p)
	}
	if got := h.tokenContents(t); got != "write" {
		t.Errorf("the task's GitHub token asks contents %q, want write from the Box's lines", got)
	}
}

func TestABoxsGrantPastTheOrganisationsSettingsIsRefusedAtSaveWithItsLine(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	text := "permissions:\n  hosts:\n    - docs.example.org\n  forge:\n    example-org/elsewhere: [read]\n"
	h.putSpec("kai", 0, text).has(t, http.StatusUnprocessableEntity, "errors", "\"line\":5", "not installed on example-org/elsewhere")
	h.putSpec("kai", 0, "permissions:\n  forge:\n    \".\": [read]\n").has(t, http.StatusUnprocessableEntity, "no repository")
}

func TestABoxsGrantTheOrganisationLaterForbidsIsDroppedWhenThePolicyIsComposed(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.seed(working("41", domain.Running, h.b.Key))
	h.handOver(h.b.Key, "", "41")
	text := boxShopPush + "    example-org/elsewhere: [read, push]\n"
	w := domain.TaskSpecWrite{File: domain.BoxSpecFile(h.b.Key), Text: text, By: "kai", At: time.Now()}
	if _, err := h.store.SaveTaskSpec(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	if p := h.policyOf(t, h.b.Key, h.box); pushesTo(p, "example-org/elsewhere") || p.NoOwnPush {
		t.Errorf("the stored lines are served pushes %+v, no own push %v, want shop-web's push alone", p.Pushes, p.NoOwnPush)
	}
}

func TestOnlyTheBoxsMakerSavesAGrant(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.putSpec("Mia", 0, boxShopRead).has(t, http.StatusForbidden, domain.ErrNotBoxOwner.Error())
	h.savedSpec(t, 0, boxShopRead)
}

func TestAHeldBoxWithNoTaskGetsItsLinesGrant(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.sql("UPDATE boxes SET repo_host = $2, repo_path = $3 WHERE key = $1", string(h.b.Key), string(shopWeb.Host), string(shopWeb.Path))
	before := h.policyOf(t, h.b.Key, h.box)
	h.savedSpec(t, 0, "permissions:\n  forge:\n    \".\": [read, push]\n")
	if p := h.policyOf(t, h.b.Key, h.box); p.NoOwnPush || p.Version <= before.Version {
		t.Errorf("the Box is served no own push %v at version %d, want push above version %d", p.NoOwnPush, p.Version, before.Version)
	}
	if got := h.tokenContents(t); got != "write" {
		t.Errorf("the Box's GitHub token asks contents %q, want write", got)
	}
}

func TestAnAgentsProposalThatAddsAGitHubGrantToItsBoxsLinesWaitsForItsMaker(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxShopRead)
	if text, isErr := h.proposesBox(boxShopPush); isErr || text != boxWidens {
		t.Fatalf("error %v, %q, want %q", isErr, text, boxWidens)
	}
	if v := h.boxLines(t, h.b.Key); v.N != 1 {
		t.Errorf("the proposal saved v%d, want the lines left at v1", v.N)
	}
}

func TestAnAgentsProposalThatDropsAGitHubGrantTakesEffectWithNoPerson(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxShopPush)
	if text, isErr := h.proposesBox(boxShopRead); isErr || text != boxNarrows {
		t.Fatalf("error %v, %q, want %q", isErr, text, boxNarrows)
	}
	if got := h.tokenContents(t); got != "read" {
		t.Errorf("after the narrowing the task's token asks contents %q, want read", got)
	}
}
