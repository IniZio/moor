package main

import (
	"context"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// A person with no agent key who mentions moor reads, in the thread and to them alone, why nothing started and where to add
// the key. Nothing is posted in the channel and no task starts.
func TestAMentionByAPersonWithNoAgentKeyIsToldWhyAndWhereToAddItToThemAlone(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.setKey(kaiPerson, false)
	p := linkedReplica(t, r)
	root := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
	want := "Not started: " + domain.DefaultHarness + " needs your own key. Add it in moor: <" + slackPublic + "/settings/keys?set=" + domain.DefaultHarness + ">."
	es := r.fake.Ephemerals()
	if len(es) != 1 || es[0].User != slackKai || es[0].ThreadTS != root.TS || es[0].Text != want {
		t.Fatalf("notes %+v, want %q to Kai alone in the thread", es, want)
	}
	if r.posts() != 0 || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Errorf("%d posts and %d tasks, want nothing in the channel and no task", r.posts(), r.count("SELECT count(*) FROM tasks"))
	}
}

// A guest who mentions moor reads, to them alone, the sentence moor answers a person it takes no request from and why it
// took none. Nothing is posted, no thread or task is stored, and a resend of the same mention says it once.
func TestAMentionByAGuestIsAnsweredToTheGuestAloneOnceAndStoresNothing(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.fake.AddUser(slacktest.User{ID: "U0GST", Name: "gus", DisplayName: "Gus", Email: "gus@example.com", Guest: true})
	p := linkedReplica(t, r)
	sent := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: "U0GST", Text: slackLine, EventID: "EvGUEST"})
	r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: "U0GST", Text: slackLine, EventID: "EvGUEST"})
	want := domain.SaidNotMember + " Your request came from a guest account."
	es := r.fake.Ephemerals()
	if len(es) != 1 || es[0].User != "U0GST" || es[0].ThreadTS != sent.TS || es[0].Text != want {
		t.Fatalf("notes %+v, want %q to the guest alone, once", es, want)
	}
	if _, found := p.thread(t, shopChan+"/"+sent.TS); found || r.posts() != 0 || r.count("SELECT count(*) FROM tasks") != 0 {
		t.Errorf("a guest's mention opened a thread, posted %d or started a task", r.posts())
	}
	if out := p.outcome(t, sent.EventID); out != "refused (a guest account): "+domain.SaidNotMember {
		t.Errorf("outcome %q, want the one it stored today", out)
	}
}

// A writer with an email no moor person has is told so, and the one step that exists depends on how the deployment signs
// people in: under OpenID a person is their email, so signing in at the portal makes them one. Under any other sign-in no
// Slack account is matched to a person, and the note promises nothing.
func TestAMentionByAnEmailNoMoorPersonHasIsToldTheStepItsSignInGives(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		byEmail bool
		want    string
	}{
		"openid": {true, domain.SaidNotMember + " Your request came from an email no moor person has. Sign in to moor at <" + slackPublic + "> with the email of your Slack account, then mention moor again."},
		"github": {false, domain.SaidNotMember + " Your request came from an email no moor person has. This moor does not sign people in by email, so it cannot match your Slack account to a person."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := cardRig(t)
			r.known = func(context.Context, domain.Person) (bool, error) { return false, nil }
			r.notByEmail = !c.byEmail
			p := linkedReplica(t, r)
			sent := r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine})
			es := r.fake.Ephemerals()
			if len(es) != 1 || es[0].User != slackKai || es[0].ThreadTS != sent.TS || es[0].Text != c.want {
				t.Fatalf("notes %+v, want %q to Kai alone", es, c.want)
			}
			if _, found := p.thread(t, shopChan+"/"+sent.TS); found || r.posts() != 0 || r.count("SELECT count(*) FROM tasks") != 0 {
				t.Errorf("a refused writer opened a thread, posted %d or started a task", r.posts())
			}
		})
	}
}
