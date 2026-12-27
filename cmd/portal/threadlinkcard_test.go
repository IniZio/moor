package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// slackOps is a repository moor knows whose settings link it to #shop by name.
var slackOps = domain.Repo{Host: "github.com", Path: "oursky/shop-ops"}

// linkCardRig is a thread Kai started in channel, with the home as its place and no repository of its own, on a portal
// that knows the App's repositories and shows proposals as cards. shop-api names #both by id, shop-docs by name, and
// shop-ops names #shop by name; shop-web names no channel.
func linkCardRig(t *testing.T, channel string) *proposalRig {
	t.Helper()
	r := cardRig(t)
	r.home, r.stored = slackHome, true
	p := linkedReplica(t, r)
	for repo, text := range map[domain.Repo]string{slackAPI: "slack: " + bothChan + "\n", slackDocs: "slack: \"#both\"\n", slackOps: "slack: \"#shop\"\n"} {
		if _, err := p.db.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Text: text, By: "Mia", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	gh := githubtest.NewForTest(t)
	gh.AddInstallation("oursky", false, string(slackHome.Path), string(slackWeb.Path), string(slackAPI.Path), string(slackDocs.Path), string(slackOps.Path))
	appKey, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, _ := base64.StdEncoding.DecodeString(testKeyB64)
	cfg := config{listen: "127.0.0.1:0", database: r.dsn, userHeader: userHeader, orgName: "oursky", secretKey: key, publicURL: slackPublic, notifyEvery: time.Hour}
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
	a.setApp(appKey)
	a.do(put("Mia", 0, appDoc(gh.URL()))).has(t, http.StatusOK)
	pt.repos.Refresh(context.Background())
	root := r.mentionAndPass(p, slacktest.Mention{Channel: channel, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, channel+"/"+root.TS)
	for _, rep := range []task.Report{{Kind: task.SlotTaken, Runner: "build-1"}, {Kind: task.PartsUp, Run: 1}} {
		if _, err := p.tasks.Report(context.Background(), th.Task, rep); err != nil {
			t.Fatal(err)
		}
	}
	return &proposalRig{r: r, p: p, pt: pt, a: a, task: th.Task, root: root.TS}
}

// link has the thread's agent propose linking repo through the propose tool, and waits for its card.
func (h *proposalRig) link(t *testing.T, repo domain.Repo) (domain.Ask, slacktest.Message) {
	t.Helper()
	text, isErr := h.a.propose(string(h.task), map[string]any{"why": "Link " + repo.Name() + "\n\nThe person asked for a fix there.", "repository": repo.Path})
	h.pt.cards.wait()
	list, err := h.a.store().Asks(context.Background(), h.task)
	if err != nil || isErr || len(list) != 1 || list[0].Spec == nil || list[0].Spec.Repo != repo {
		t.Fatalf("propose: error %v %q, asks %+v %v, want one link of %s", isErr, text, list, err, repo)
	}
	return list[0], h.cardOf(t, list[0])
}

// Kai presses Apply on the card of the link of shop-web in a thread of channel: the card showed the repository, the
// channel's one-line diff and both buttons; shop-web's settings gain one version with the slack line, the card is
// edited to the answer, and the agent is owed the sentence once.
func wantLinkAppliedFromTheCard(t *testing.T, channel string) {
	t.Helper()
	h := linkCardRig(t, channel)
	ask, card := h.link(t, slackWeb)
	text, buttons := sectionOf(t, card)
	t.Logf("card: %q buttons %+v", text, buttons)
	line := "+ slack: \"" + channel + "\""
	if !strings.Contains(text, "Links "+slackWeb.String()+" to this thread's Slack channel.") || !strings.Contains(text, line) ||
		strings.Count(text, "\n+") != 1 || len(buttons) != 2 || buttons[0].Label != "Apply" || buttons[1].Label != "Drop" {
		t.Fatalf("card %q %+v, want the repository, the one line %q, Apply and Drop", text, buttons, line)
	}
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	v, err := h.a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackWeb))
	if err != nil || v.N != 1 || v.Text != "slack: \""+channel+"\"\n" {
		t.Fatalf("shop-web settings v%d %q %v, want v1 with the slack line", v.N, v.Text, err)
	}
	got := h.ask(t, ask.ID)
	want := domain.LinkedLine(slackWeb, channel, 1, []domain.ForgeGrant{{Repo: slackWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}})
	if got.Answer != "Apply" || got.By != kaiPerson || got.Decision != want || got.Delivery == domain.AnswerInCall {
		t.Errorf("ask %+v, want Kai's Apply and %q owed to the agent", got, want)
	}
	after, _ := h.r.fake.Message(channel, card.TS)
	if text, buttons := sectionOf(t, after); !strings.HasPrefix(text, "*Proposal* · Applied by kai@example.com\nLink shop-web") || len(buttons) != 0 {
		t.Errorf("card after %q %+v, want the answer and no button", text, buttons)
	}
	tk, err := h.a.store().Load(context.Background(), h.task)
	if err != nil || len(tk.Grant(slackWeb)) == 0 || !tk.OwnsNoRepo {
		t.Errorf("thread %+v %v, want read on shop-web and still no repository of its own", tk.Repos, err)
	}
}

func TestApplyOnTheSlackCardLinksARepositoryToAChannelNoRepositoryNames(t *testing.T) {
	t.Parallel()
	wantLinkAppliedFromTheCard(t, quietChan)
}

func TestApplyOnTheSlackCardLinksARepositoryToAChannelTwoRepositoriesName(t *testing.T) {
	t.Parallel()
	wantLinkAppliedFromTheCard(t, bothChan)
}

// In #both, which shop-api names by id and shop-docs by name, both are linked here already, and shop-ops, which names
// #shop by name, is linked elsewhere: the sentences a mention's reading of the channel makes true.
func TestOnTheSlackRigALinkReadsTheChannelByIDAndByName(t *testing.T) {
	t.Parallel()
	h := linkCardRig(t, bothChan)
	for repo, want := range map[domain.Repo]string{slackAPI: domain.LinkHere(slackAPI), slackDocs: domain.LinkHere(slackDocs), slackOps: domain.LinkElsewhere(slackOps, "#shop")} {
		if text, isErr := h.a.propose(string(h.task), map[string]any{"why": "Link it", "repository": repo.Path}); !isErr || strings.TrimSpace(text) != want {
			t.Errorf("%s: error %v %q, want %q", repo.Path, isErr, text, want)
		}
	}
	if got, _ := h.a.store().Asks(context.Background(), h.task); len(got) != 0 {
		t.Errorf("refused links kept %+v", got)
	}
}
