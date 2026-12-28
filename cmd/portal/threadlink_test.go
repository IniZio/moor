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
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/taskspec"
)

// linkRig is a Slack thread in #both, among shop-tools and shop-lib with no repository of its own, running, and the
// portal's asks over the same store.
type linkRig struct {
	*hookRig
	id domain.TaskID
	ak asks
}

func newLinkRig(t *testing.T, more ...domain.Repo) *linkRig {
	t.Helper()
	r := specReadRig(t)
	r.allow(string(teamHome.Path), string(shopWeb.Path), string(uiKit.Path))
	id := threadOn(t, r.app, shopTools, shopLib)
	inThread(t, r.app, id, "T0/"+bothChan+"/1.0")
	known := append([]domain.Repo{teamHome, shopWeb, shopTools, shopLib, uiKit}, more...)
	f := slacktest.NewForTest(t)
	f.AddChannel(slacktest.Channel{ID: bothChan, Name: "both"})
	r.portal.cards.poster.API = f.API()
	r.portal.cards.poster.Token = func(context.Context) (string, error) { return slacktest.BotToken, nil }
	ak := linkAsks(t, r.app, known)
	ak.channels = r.portal.cards.channelRef
	return &linkRig{hookRig: r, id: id, ak: ak}
}

// inThread keeps id as the task of the Slack thread ref, and has its agent running.
func inThread(t *testing.T, a *app, id domain.TaskID, ref string) {
	t.Helper()
	ctx := context.Background()
	svc, db := a.tasks()
	k := domain.ThreadKey{Surface: "slack", Ref: ref}
	if _, err := db.OpenThread(ctx, k, domain.Thread{StartedBy: "Mia", Line: &domain.MessageData{}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartThread(ctx, k, id); err != nil {
		t.Fatal(err)
	}
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := svc.Report(ctx, id, rep); err != nil {
			t.Fatal(err)
		}
	}
}

func linkAsks(t *testing.T, a *app, known []domain.Repo) asks {
	t.Helper()
	svc, db := a.tasks()
	box, err := secretbox.New(a.key)
	if err != nil {
		t.Fatal(err)
	}
	org := settings.New(db, yamlParser{}, box, systemClock{}, nil)
	return asks{
		tokens: newTokens(a.key), db: db, tasks: svc, repoSpecs: repospec.New(db, repoSpecParser{}, systemClock{}, org, nil, ""),
		taskSpecs: taskspec.New(db, taskSpecParser{}, systemClock{}), homeRepo: teamHome,
		reach: linkReach{known: func(context.Context) ([]domain.Repo, error) { return known, nil }, install: func(context.Context) string { return linkInstall }},
	}
}

// linkInstall is the page the rig's GitHub App is installed from.
const linkInstall = "https://github.com/apps/moor-fake/installations/new"

func (r *linkRig) saveSettings(t *testing.T, repo domain.Repo, text string) {
	t.Helper()
	if _, err := r.store().SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Base: r.settingsOf(t, repo).N, Text: text, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func (r *linkRig) link(t *testing.T, repo domain.Repo, why string) domain.Ask {
	t.Helper()
	ask, err := r.ak.ProposeLink(context.Background(), r.id, r.taskToken(string(r.id)), domain.Ask{Key: "link-" + repo.Name(), Kind: domain.AskPropose, Text: why}, repo.String())
	if err != nil {
		t.Fatal(err)
	}
	return ask
}

func (r *linkRig) settingsOf(t *testing.T, repo domain.Repo) domain.SettingsVersion {
	t.Helper()
	v, err := r.store().LatestRepoSpec(context.Background(), domain.RepoSettings(repo))
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	return v
}

func (r *linkRig) holds(t *testing.T, repo domain.Repo) []domain.TaskRepo {
	t.Helper()
	tk, err := r.store().Load(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(slices.Clone(tk.Repos), func(x domain.TaskRepo) bool { return x.Repo != repo })
}

func (r *linkRig) stored(t *testing.T) []domain.Ask {
	t.Helper()
	list, err := r.store().Asks(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (r *linkRig) askNow(t *testing.T, id int64) domain.Ask {
	t.Helper()
	for _, a := range r.stored(t) {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no ask %d", id)
	return domain.Ask{}
}

// The propose tool refuses each link it may not make in one sentence the agent can act on, and keeps no ask.
func TestTheProposeToolRefusesALinkItMayNotMakeInOneSentence(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	r.saveSettings(t, uiKit, "slack: \"#ui\"\n")
	r.saveSettings(t, shopLib, "slack: "+bothChan+"\n")
	plain := threadOn(t, r.app, shopTools, shopLib)
	r.startOwn("90")
	for _, c := range []struct {
		name, task string
		args       map[string]any
		want       string
	}{
		{"unknown", string(r.id), map[string]any{"why": "w", "repository": "example-org/nope"}, domain.LinkUnknown("example-org/nope", linkInstall)},
		{"linked elsewhere", string(r.id), map[string]any{"why": "w", "repository": "example-org/ui-kit"}, domain.LinkElsewhere(uiKit, "#ui")},
		{"linked here", string(r.id), map[string]any{"why": "w", "repository": "example-org/shop-lib"}, domain.LinkHere(shopLib)},
		{"a second line as text", string(r.id), map[string]any{"why": "w", "repository": "example-org/shop-web", "text": "setup: make\n"}, domain.LinkAlone},
		{"another target", string(r.id), map[string]any{"why": "w", "repository": "example-org/shop-web", "target": "task_spec"}, domain.LinkAlone},
		{"no thread", string(plain), map[string]any{"why": "w", "repository": "example-org/shop-web"}, domain.LinkNoThread},
		{"own repository", "90", map[string]any{"why": "w", "repository": "example-org/shop-web"}, domain.LinkOwnRepo},
	} {
		text, isErr := r.propose(c.task, c.args)
		if !isErr || strings.TrimSpace(text) != c.want {
			t.Errorf("%s: error %v, %q, want %q", c.name, isErr, text, c.want)
		}
	}
	if got := r.stored(t); len(got) != 0 {
		t.Errorf("refused links kept %+v", got)
	}
}

// The agent proposes linking shop-web through the tool; Apply saves the one slack line with the thread's channel as a
// new version, tells the agent once, and the running thread holds shop-web read at its proxy and nothing of its keys.
func TestApplyOfALinkSavesTheSlackLineAndGivesTheRunningThreadItsAccess(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	before := r.settingsOf(t, shopWeb)
	text, isErr := r.propose(string(r.id), map[string]any{"why": "Link shop-web to #general\n\nThe person asked for a fix there.", "repository": "example-org/shop-web"})
	list := r.stored(t)
	if isErr || len(list) != 1 || list[0].Spec == nil || list[0].Spec.Repo != shopWeb {
		t.Fatalf("propose: error %v %q, asks %+v, want one link of shop-web", isErr, text, list)
	}
	ask := list[0]
	if want := before.Text + "slack: \"" + bothChan + "\"\n"; ask.Spec.Text != want || ask.Spec.Base != before.N {
		t.Fatalf("proposed v%d %q, want v%d %q", ask.Spec.Base, ask.Spec.Text, before.N, want)
	}
	r.answerSpec(string(r.id), ask, "Apply").has(t, http.StatusOK)
	after, got := r.settingsOf(t, shopWeb), r.askNow(t, ask.ID)
	if after.N != before.N+1 || after.Text != ask.Spec.Text {
		t.Errorf("shop-web settings v%d %q, want v%d with the line", after.N, after.Text, before.N+1)
	}
	wantLine := domain.LinkedLine(shopWeb, bothChan, before.N+1, []domain.ForgeGrant{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}})
	if got.Answer != "Apply" || got.Decision != wantLine || got.Delivery == domain.AnswerInCall {
		t.Errorf("ask %+v, want Apply and the line %q due once", got, wantLine)
	}
	r.wantReadsShopWeb(t)
}

// wantReadsShopWeb checks that the thread holds read on shop-web once, at its Box proxy too, and still owns none.
func (r *linkRig) wantReadsShopWeb(t *testing.T) {
	t.Helper()
	if held := r.holds(t, shopWeb); len(held) != 1 || !slices.Equal(held[0].Actions, []domain.ForgeAction{domain.ForgeRead}) {
		t.Errorf("the thread holds %+v on shop-web, want read once", held)
	}
	if p := r.boxPolicy(t, r.id); !slices.Equal(grantOn(p, shopWeb), []string{"read"}) || !hasRepo(p.Allowed, shopWeb) {
		t.Errorf("box policy: API %v, allowed %v, want read and a git fetch of shop-web", grantOn(p, shopWeb), p.Allowed)
	}
	tk, err := r.store().Load(context.Background(), r.id)
	if _, owns := tk.SettingsRepo().Repo(); err != nil || owns || !tk.OwnsNoRepo {
		t.Errorf("the thread owns a repository after the link: %+v %v", tk, err)
	}
}

// A person whose sight does not reach shop-web cannot apply its link: nothing saved, the ask open for the next press.
func TestALinkIsRefusedToAPersonWhoseSightMissesTheRepository(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	before := r.settingsOf(t, shopWeb)
	ask := r.link(t, shopWeb, "Link shop-web")
	sight := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: shopTools, Push: true}}, FetchedAt: time.Now()}, "GitHub", time.Now())
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", sight)
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "shop-web is not among the repositories you reach") {
		t.Errorf("Apply: %v, want refused for sight", err)
	}
	if got := r.askNow(t, ask.ID); got.Answered || r.settingsOf(t, shopWeb).N != before.N || len(r.holds(t, shopWeb)) != 0 {
		t.Errorf("ask %+v, settings v%d, holds %+v, want all unchanged", got, r.settingsOf(t, shopWeb).N, r.holds(t, shopWeb))
	}
	if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
		t.Errorf("the next Apply: %v, want it decided", err)
	}
}

// A person whose sight reaches shop-web but whose reach is two hours old cannot grant its read: the check runs before the
// save, so nothing is saved, the ask stays open, and the refusal is one plain sentence.
func TestALinkWhoseGrantIsRefusedSavesNothingAndStaysOpen(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	before := r.settingsOf(t, shopWeb)
	ask := r.link(t, shopWeb, "Link shop-web")
	now := time.Now()
	sight := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: shopWeb, Push: true}}, FetchedAt: now.Add(-2 * time.Hour)}, "GitHub", now)
	_, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", sight)
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), "which you cannot grant: GitHub has not answered since") || strings.Contains(err.Error(), "\n") {
		t.Errorf("Apply: %v, want refused in one sentence for the grant", err)
	}
	if got := r.askNow(t, ask.ID); got.Answered || r.settingsOf(t, shopWeb).N != before.N || len(r.holds(t, shopWeb)) != 0 {
		t.Errorf("ask %+v, settings v%d, holds %+v, want all unchanged", got, r.settingsOf(t, shopWeb).N, r.holds(t, shopWeb))
	}
}

// Apply again on a link applied without its grant, after a person removed the slack line: refused in one plain
// sentence, nothing granted.
func TestApplyAgainOfALinkWhoseSlackLineWasRemovedGrantsNothing(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	ctx := context.Background()
	before := r.settingsOf(t, shopWeb)
	ask := r.link(t, shopWeb, "Link shop-web")
	if _, err := r.ak.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: shopWeb, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, By: "Mia"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store().AnswerAsk(ctx, r.id, ask.ID, "Apply", "Linked.", "Mia"); err != nil {
		t.Fatal(err)
	}
	r.saveSettings(t, shopWeb, before.Text)
	_, err := r.ak.Answer(ctx, r.id, ask.ID, "Apply", "Mia", domain.Sight{})
	if !errors.Is(err, domain.ErrRefused) || !strings.Contains(err.Error(), domain.LinkRemoved(shopWeb)) || strings.Contains(err.Error(), "\n") {
		t.Errorf("Apply again: %v, want refused with %q", err, domain.LinkRemoved(shopWeb))
	}
	if held := r.holds(t, shopWeb); len(held) != 0 {
		t.Errorf("the thread holds %+v on shop-web after the link was removed, want none", held)
	}
}

// Drop changes nothing: no version, no grant.
func TestDropOfALinkChangesNothing(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	before := r.settingsOf(t, shopWeb)
	ask := r.link(t, shopWeb, "Link shop-web")
	if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Drop", "Mia", domain.Sight{}); err != nil {
		t.Fatal(err)
	}
	if r.settingsOf(t, shopWeb).N != before.N || len(r.holds(t, shopWeb)) != 0 || r.askNow(t, ask.ID).Answer != "Drop" {
		t.Errorf("Drop changed something: settings v%d, holds %+v", r.settingsOf(t, shopWeb).N, r.holds(t, shopWeb))
	}
}

// A run that stopped after the save, before the answer, then an Apply again: the link saved once, answered, granted.
func TestApplyAfterARunStoppedPastTheSaveEndsLinkedOnce(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	ask := r.link(t, shopWeb, "Link shop-web")
	if _, err := r.ak.repoSpecs.Save(context.Background(), domain.RepoSpecSave{Repo: shopWeb, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, By: "Mia"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
		t.Fatalf("Apply again: %v", err)
	}
	if v := r.settingsOf(t, shopWeb); v.N != ask.Spec.Base+1 || len(r.holds(t, shopWeb)) != 1 || r.askNow(t, ask.ID).Answer != "Apply" {
		t.Errorf("settings v%d, holds %+v, ask %+v, want one version, one grant, Apply", v.N, r.holds(t, shopWeb), r.askNow(t, ask.ID))
	}
}

// A run that stopped after the answer, before the grant, then an Apply again: the grant is present once.
func TestApplyAgainAfterARunStoppedPastTheAnswerGivesTheGrant(t *testing.T) {
	t.Parallel()
	r := newLinkRig(t)
	ask := r.link(t, shopWeb, "Link shop-web")
	ctx := context.Background()
	if _, err := r.ak.repoSpecs.Save(ctx, domain.RepoSpecSave{Repo: shopWeb, SettingsSave: domain.SettingsSave{Base: ask.Spec.Base, Text: ask.Spec.Text, By: "Mia"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store().AnswerAsk(ctx, r.id, ask.ID, "Apply", "Linked.", "Mia"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := r.ak.Answer(ctx, r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
			t.Fatalf("Apply again: %v", err)
		}
	}
	if v := r.settingsOf(t, shopWeb); v.N != ask.Spec.Base+1 || len(r.holds(t, shopWeb)) != 1 {
		t.Errorf("settings v%d, holds %+v, want one version and the grant once", v.N, r.holds(t, shopWeb))
	}
}

// Two replicas press Apply at one instant, the first held at its save: the second is told someone is deciding, and the
// link ends saved once and granted once, in each of 20 runs.
func TestTwoAppliesOfALinkAtOnceSaveOnceAndGrantOnce(t *testing.T) {
	t.Parallel()
	var repos []domain.Repo
	for i := range 20 {
		repos = append(repos, domain.Repo{Host: "github.com", Path: domain.RepoPath("example-org/race-" + string(rune('a'+i)))})
	}
	r := newLinkRig(t, repos...)
	other := linkAsks(t, r.app, nil)
	for run, repo := range repos {
		ask := r.link(t, repo, "Link "+repo.Name())
		g := holdSaves(t, r.dsn)
		done := goDone(func() {
			if _, err := r.ak.Answer(context.Background(), r.id, ask.ID, "Apply", "Mia", domain.Sight{}); err != nil {
				t.Errorf("run %d: the first Apply: %v", run, err)
			}
		})
		until(t, "the first Apply held at its save", func() bool { return g.waiting(waitsOnSave) == 1 })
		if _, err := other.Answer(context.Background(), r.id, ask.ID, "Apply", "Kai", domain.Sight{}); !errors.Is(err, errDecidingNow) {
			t.Errorf("run %d: the second Apply: %v, want someone deciding", run, err)
		}
		g.open()
		until(t, "the first Apply done", done)
		if v := r.settingsOf(t, repo); v.N != 1 || len(r.holds(t, repo)) != 1 {
			t.Fatalf("run %d: settings v%d, holds %+v, want one version and one grant", run, v.N, r.holds(t, repo))
		}
	}
}
