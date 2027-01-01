package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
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
	h.putSpec("kai", 0, "permissions:\n  forge:\n    \".\": [read]\n").has(t, http.StatusUnprocessableEntity, "\"line\":3", "no repository")
	h.putSpec("kai", 0, "permissions:\n  forge:\n    '.': [read]\n").has(t, http.StatusUnprocessableEntity, "\"line\":3", "no repository")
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

// makerSights is each maker's stored GitHub sight, as the sign-in keeps it.
type makerSights map[domain.Person]domain.Sight

func (m makerSights) SightOf(_ context.Context, p domain.Person) (domain.Sight, error) {
	return m[p], nil
}

type heldBoxOf struct{ b domain.Box }

func (h heldBoxOf) BoxOf(context.Context, domain.Person, string) (domain.Box, error) { return h.b, nil }

// agedMaker is kai, who pushes to shop-web, as GitHub last told it age ago.
func agedMaker(age time.Duration) domain.Sight {
	now := time.Now()
	return domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: shopWeb, Push: true}}, FetchedAt: now.Add(-age)}, "GitHub", now)
}

// reachOf is the Box lines and the asks of h's portal, with kai's stored sight as sight and the App on shop-web alone.
func (h heldRig) reachOf(t *testing.T, sight domain.Sight) (boxSpecs, asks) {
	t.Helper()
	box, err := secretbox.New(h.key)
	if err != nil {
		t.Fatal(err)
	}
	installed := func(context.Context) ([]domain.Repo, error) { return []domain.Repo{shopWeb}, nil }
	bs := boxSpecs{boxes: heldBoxOf{h.b}, db: h.store, org: settings.New(h.store, yamlParser{}, box, systemClock{}, nil), reach: boxReach{installed, makerSights{"kai": sight}}}
	return bs, linkAsks(t, h.app, nil).boxing(bs)
}

func TestAMakerWhoseGitHubRepositoriesWereReadTooLongAgoCannotSaveAGrant(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	old, _ := h.reachOf(t, agedMaker(2*time.Hour))
	_, err := old.SaveBoxSpec(context.Background(), "kai", string(h.b.Key), 0, boxShopPush)
	var invalid *domain.InvalidSettingsError
	if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || invalid.Problems[0].Line != 3 || !strings.Contains(invalid.Problems[0].Message, "has not answered since") {
		t.Fatalf("a save on a reach read two hours ago: %v, want the grant's line 3 refused for the old reach", err)
	}
	fresh, _ := h.reachOf(t, agedMaker(time.Minute))
	if _, err := fresh.SaveBoxSpec(context.Background(), "kai", string(h.b.Key), 0, boxShopPush); err != nil {
		t.Errorf("a save on a reach read a minute ago: %v, want it saved", err)
	}
}

func TestAnAgentsNarrowingIsNotRefusedForItsMakersOldReach(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxShopPush)
	_, old := h.reachOf(t, agedMaker(2*time.Hour))
	in := domain.Ask{Text: "Read shop-web alone", Spec: &domain.SpecChange{Text: boxShopRead}}
	got, err := old.ProposeBox(context.Background(), "41", h.taskToken("41"), in)
	if err != nil || !got.Saved || h.boxLines(t, h.b.Key).Text != boxShopRead {
		t.Errorf("the narrowing answered %+v, %v, want v2 saved with read alone", got, err)
	}
}

func TestAMakerWithAnOldReachCannotApplyABoxAskThatAddsAGrant(t *testing.T) {
	t.Parallel()
	h := boxTask(t, boxShopRead)
	_, old := h.reachOf(t, agedMaker(2*time.Hour))
	in := domain.Ask{Key: "push", Text: "Push to shop-web", Spec: &domain.SpecChange{Text: boxShopPush}}
	if got, err := old.ProposeBox(context.Background(), "41", h.taskToken("41"), in); err != nil || got.Ask.ID == 0 {
		t.Fatalf("the proposal answered %+v, %v, want an ask opened on the maker's last known reach", got, err)
	}
	_, err := old.Answer(context.Background(), "41", h.boxAsk(t).ID, domain.ApplyAnswer, "kai", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "has not answered since") {
		t.Errorf("Apply on a reach read two hours ago: %v, want refused for the old reach", err)
	}
	if v := h.boxLines(t, h.b.Key); v.N != 1 || h.boxAsk(t).Answered {
		t.Errorf("after the refused Apply the lines are v%d, the ask answered %v, want v1 and the ask open", v.N, h.boxAsk(t).Answered)
	}
}
