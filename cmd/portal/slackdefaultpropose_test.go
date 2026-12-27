package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
	"github.com/IniZio/moor/internal/domain"
)

// proposeMark has the task of shop-docs propose the mapping form of the slack key, checks the card a person sees, and
// applies it.
func (a *app) proposeMark(t *testing.T) {
	t.Helper()
	edit := map[string]any{"key": "slack", "value": `{channel: "#both", default: true}`}
	if text, isErr := a.propose("41", map[string]any{"why": "Make shop-docs the default of #both", "target": "repo_spec", "edits": []any{edit}}); isErr {
		t.Fatalf("propose: %s", text)
	}
	asks := a.asksOf("41")
	if len(asks) != 1 || asks[0].RepoSpec == nil {
		t.Fatalf("asks %+v, want one proposal of the repository settings", asks)
	}
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Make shop-docs the default of #both")
	page.hasDiffLine(t, "removed", `- slack: "#both"`)
	page.hasDiffLine(t, "added", `+ slack: {channel: "#both", default: true}`)
	a.answerSpec("41", domain.Ask{ID: asks[0].ID}, "Apply").has(t, http.StatusOK, `"answer":"Apply"`)
}

// The agent sets the mark as it sets any repository setting: a proposal a person applies. The card shows the key as a
// changed line, and the next mention in the channel starts with no card.
func TestAProposalOfTheMappingFormAppliesAndTheNextMentionStartsWithNoCard(t *testing.T) {
	t.Parallel()
	r := cardRig(t)
	r.stored = true
	a := newAppOn(t, r.dsn)
	a.saveSpec(slackAPI, 0, "slack: C0BOTH\n")
	a.saveSpec(slackDocs, 0, "setup: make setup\nslack: \"#both\"\n")
	proposer := seeded("41", 1, domain.Running, "Mia")
	proposer.Repo = slackDocs
	a.seed(proposer)
	p := linkedReplica(t, r)

	first := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	if th, _ := p.thread(t, bothChan+"/"+first.TS); th.Task != "" || len(r.bots()) != 1 || r.bots()[0].Text != askCard {
		t.Fatalf("before the mark: task %q, posted %+v, want the card and no task", th.Task, r.bots())
	}
	a.proposeMark(t)
	if spec, err := a.store().LatestRepoSpec(context.Background(), domain.RepoSettings(slackDocs)); err != nil || spec.Text != "setup: make setup\nslack: {channel: \"#both\", default: true}\n" {
		t.Fatalf("stored %q (%v), want the mapping form saved beside the setup line", spec.Text, err)
	}

	next := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	th, _ := p.thread(t, bothChan+"/"+next.TS)
	if got, err := p.db.Load(context.Background(), th.Task); err != nil || got.Repo != slackDocs {
		t.Fatalf("after the mark: task on %v (%v), want shop-docs", got.Repo, err)
	}
	if posted := r.bots(); len(posted) != 2 || strings.Contains(posted[1].Text, askCard) || !strings.HasPrefix(posted[1].Text, "*shop-docs* · ") {
		t.Errorf("posted %+v, want the old card and then one status naming shop-docs, no second card", posted)
	}
}
