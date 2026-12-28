package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// unlinkedRig is a rig with a home whose settings give prompts read and push, and a replica linked to the fake Slack.
func unlinkedRig(t *testing.T) (*slackRig, *slackReplica) {
	t.Helper()
	r := cardRig(t)
	r.home = slackHome
	return r, linkedReplica(t, r)
}

// A mention in a channel no repository names starts one task that owns no repository and holds no GitHub access: nothing
// on the home, whose settings give prompts read and push here, and nothing on any repository. No card asks which
// repository and no refusal is posted. The agent is told so, and which repositories have settings in moor, not which ones
// the GitHub App is installed on.
func TestAMentionInAChannelNoRepositoryNamesStartsOneThreadWithNoGitHubAccess(t *testing.T) {
	t.Parallel()
	r, p := unlinkedRig(t)
	p.hasSettings(t, slackDocs, slackWeb)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	th, found := p.thread(t, quietChan+"/"+root.TS)
	if !found || th.Task == "" {
		t.Fatalf("thread %+v %v, want its task started", th, found)
	}
	got, err := p.db.Load(context.Background(), th.Task)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OwnsNoRepo || !got.InThread || got.Repo != slackHome {
		t.Errorf("task on %v owning none %v in thread %v, want a thread's task placed on the home", got.Repo, got.OwnsNoRepo, got.InThread)
	}
	wantNoAccess(t, got)
	if n := r.count("SELECT count(*) FROM tasks"); n != 1 {
		t.Errorf("%d tasks, want the one", n)
	}
	if posted := r.bots(); len(posted) != 1 {
		t.Errorf("posted %+v, want the one status", posted)
	}
	wantNoCardOrRefusal(t, r.bots())
	wantToldNoChannel(t, got.Prompt, slackLine, "These repositories have settings in moor:\n- github.com/oursky/shop-docs\n- github.com/oursky/shop-web\nIf the work needs one")
	if strings.Contains(got.Prompt, "shop-api") {
		t.Errorf("prompt %q names shop-api, which the App reaches and no settings name", got.Prompt)
	}
}

// With no settings in moor yet the agent is told so in one sentence, and that it may still propose any repository the
// person names.
func TestAMentionInAChannelNoRepositoryNamesWithNoSettingsTellsTheAgentItMayStillProposeAny(t *testing.T) {
	t.Parallel()
	r, p := unlinkedRig(t)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, quietChan+"/"+root.TS)
	got, err := p.db.Load(context.Background(), th.Task)
	if err != nil {
		t.Fatal(err)
	}
	wantToldNoChannel(t, got.Prompt, "No repository has settings in moor yet. You may still propose any repository the person names.")
	if strings.Contains(got.Prompt, "- github.com/oursky/") || strings.Contains(got.Prompt, "have settings in moor:") {
		t.Errorf("prompt %q lists repositories, want none", got.Prompt)
	}
}

// hasSettings gives each of repos a first version of its settings, which is what lists a repository in moor.
func (p *slackReplica) hasSettings(t *testing.T, repos ...domain.Repo) {
	t.Helper()
	for _, repo := range repos {
		if _, err := p.db.SaveRepoSpec(context.Background(), domain.RepoSpecWrite{Repo: repo, Text: "# Settings\n", By: "Mia", At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
}

// With a home that is no repository a channel no repository names asks which repository, as it did.
func TestAChannelNoRepositoryNamesAsksWhichRepositoryWhenTheHomeIsNoRepository(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: quietChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, quietChan+"/"+root.TS)
	if posted := r.bots(); th.Task != "" || len(posted) != 1 || posted[0].Text != askCard {
		t.Errorf("task %q, posted %+v, want the card and no task", th.Task, posted)
	}
}

// The person check of any mention holds here: a guest, a person moor does not know and a Slack Connect channel start
// nothing, in a channel no repository names as in any other.
func TestNoStrangerStartsAThreadInAChannelNoRepositoryNames(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.home = slackHome
	r.known = func(_ context.Context, who domain.Person) (bool, error) { return who != "nobody@example.com", nil }
	r.fake.AddChannel(slacktest.Channel{ID: "C0CONN", Name: "partners", ExtShared: true})
	r.fake.AddUser(slacktest.User{ID: "U0GUS", Name: "gus", Guest: true, Email: "gus@example.com"})
	r.fake.AddUser(slacktest.User{ID: "U0NOB", Name: "nob", Email: "nobody@example.com"})
	p := linkedReplica(t, r)
	for name, m := range map[string]slacktest.Mention{
		"a Slack Connect channel": {Channel: "C0CONN", User: slackKai, Text: slackLine},
		"a guest":                 {Channel: quietChan, User: "U0GUS", Text: slackLine},
		"an email no moor person": {Channel: quietChan, User: "U0NOB", Text: slackLine},
	} {
		r.mentionAndPass(p, m)
		if n := r.count("SELECT count(*) FROM tasks"); n != 0 {
			t.Fatalf("%s: %d tasks, want none", name, n)
		}
	}
}
