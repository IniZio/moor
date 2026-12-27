package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

var slackHome = domain.Repo{Host: "github.com", Path: "oursky/team-home"}

func (r *slackRig) admit(_ context.Context, repo domain.Repo) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.admitted = append(r.admitted, repo)
	return nil
}

// A mention in a channel two repositories name, none marked, posts no card: its thread's task starts at once on the
// home, holds nothing there, holds on each repository of the channel what a start there holds, and is told both. The
// status names no repository, Admit reads the home alone, and the agent's reply reaches the thread.
func TestAMentionInAChannelTwoRepositoriesNameStartsWithNoCardOnNoRepositoryOfItsOwn(t *testing.T) {
	t.Parallel()
	r := markedRig(t)
	r.home = slackHome
	r.threads = true
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, found := p.thread(t, bothChan+"/"+root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want its task started", th, found)
	}
	got, err := p.db.Load(context.Background(), th.Task)
	if err != nil {
		t.Fatal(err)
	}
	wantThreadTask(t, got)
	posted := r.bots()
	status := "Fix the login copy · runs on Kai's key · <https://moor.test/tasks/" + string(th.Task) + "|Open in moor>"
	if len(posted) != 1 || posted[0].Text != status {
		t.Errorf("posted %+v, want the one status %q, no card and no repository", posted, status)
	}
	if !slices.Equal(r.admitted, []domain.Repo{slackHome}) {
		t.Errorf("admit asked of %v, want the home alone", r.admitted)
	}
	r.wantReplyInThread(t, root)
}

// wantThreadTask checks that got runs on the home holding nothing there and read and push on both repositories of #both,
// and that its prompt lists them.
func wantThreadTask(t *testing.T, got domain.Task) {
	t.Helper()
	both := []domain.ForgeAction{domain.ForgeRead, domain.ForgePush}
	want := []domain.TaskRepo{{Repo: slackHome}, {Repo: slackAPI, Actions: both}, {Repo: slackDocs, Actions: both}}
	if got.Repo != slackHome || !slices.EqualFunc(got.Repos, want, sameTaskRepo) {
		t.Errorf("task on %v holds %+v, want the home holding nothing and %+v", got.Repo, got.Repos, want)
	}
	for _, line := range []string{"- github.com/oursky/shop-api: write\n", "- github.com/oursky/shop-docs: write\n", "Call forge_clone with the repository the work needs."} {
		if !strings.Contains(got.Prompt, line) {
			t.Errorf("prompt %q lacks %q", got.Prompt, line)
		}
	}
}

// wantReplyInThread has the agent reply to the mention sent in #both and checks the reply lands in its thread.
func (r *slackRig) wantReplyInThread(t *testing.T, sent slacktest.Sent) {
	t.Helper()
	reply := kaisReply(sent)
	reply.To.Ref = bothChan + "/" + sent.TS + "/" + sent.TS
	if _, err := r.slackReplier(nil).Reply(context.Background(), reply); err != nil {
		t.Fatal(err)
	}
	if msgs := r.bots(); len(msgs) != 2 || msgs[1].Channel != bothChan || msgs[1].ThreadTS != sent.TS || msgs[1].MarkdownText != "Changed the copy." {
		t.Errorf("posted %+v, want the reply in the thread", msgs)
	}
}

func sameTaskRepo(a, b domain.TaskRepo) bool {
	return a.Repo == b.Repo && slices.Equal(a.Actions, b.Actions)
}

// With a home, a channel's one marked repository, a channel with one repository, a line that names a repository and a
// channel no repository names route as they did.
func TestWithAHomeTheOtherMentionsRouteAsTheyDid(t *testing.T) {
	t.Parallel()
	r := markedRig(t, slackDocs)
	r.home = slackHome
	r.threads = true
	p := linkedReplica(t, r)
	cases := []struct {
		name    string
		mention slacktest.Mention
		repo    domain.Repo
	}{
		{"marked", slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine}, slackDocs},
		{"one repository", slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}, slackWeb},
		{"named", slacktest.Mention{Channel: bothChan, User: slackKai, Text: "shop-api " + slackLine}, slackAPI},
	}
	for _, c := range cases {
		root := r.mentionAndPass(p, c.mention)
		th, _ := p.thread(t, c.mention.Channel+"/"+root.TS)
		if got, err := p.db.Load(context.Background(), th.Task); err != nil || got.Repo != c.repo {
			t.Errorf("%s: task on %v (%v), want %v", c.name, got.Repo, err, c.repo)
		}
	}
	root := r.mentionAndPass(p, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, quietChan+"/"+root.TS)
	if last := r.bots()[len(r.bots())-1]; th.Task != "" || last.Text != askCard {
		t.Errorf("no repository: task %q, last post %q, want the card among all", th.Task, last.Text)
	}
}
