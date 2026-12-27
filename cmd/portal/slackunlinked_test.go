package main

import (
	"context"
	"testing"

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
// repository and no refusal is posted. The agent is told so, and which repositories moor knows.
func TestAMentionInAChannelNoRepositoryNamesStartsOneThreadWithNoGitHubAccess(t *testing.T) {
	t.Parallel()
	r, p := unlinkedRig(t)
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
	wantToldNoChannel(t, got.Prompt, slackLine, "- github.com/oursky/shop-web\n- github.com/oursky/shop-api\n- github.com/oursky/shop-docs\n")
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
