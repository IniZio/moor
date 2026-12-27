package main

import (
	"context"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// A Slack start's first turn tells the agent who wrote the line, on Slack, at its link, and that the reply tool answers
// it there, with the text once, as a GitHub mention's first turn does: a start on the channel's repository, and one on
// the repository its starter picked.
func TestASlackStartsFirstTurnSaysWhoWroteItWhereAndHowToAnswer(t *testing.T) {
	t.Parallel()
	r := newSlackRig(t)
	p := linkedReplica(t, r)
	first := func(name string, root slacktest.Sent, channel string) {
		t.Helper()
		th, _ := p.thread(t, channel+"/"+root.TS)
		got, err := p.db.Load(context.Background(), th.Task)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		head, text, _ := strings.Cut(got.Prompt, "; answer with the reply tool:\n\n")
		at := "https://" + slacktest.Domain + ".slack.com/archives/" + channel + "/p" + strings.ReplaceAll(root.TS, ".", "")
		if head != "Kai on Slack wrote at "+at || text != slackLine || strings.Count(got.Prompt, slackLine) != 1 {
			t.Errorf("%s: first turn %q, want who wrote it on Slack, its link %s, the reply tool, then the line once", name, got.Prompt, at)
		}
	}
	first("on the channel's repository", r.mentionAndPass(p, slacktest.Mention{Channel: shopChan, User: slackKai, Text: slackLine}), shopChan)
	asks := r.mentionAndPass(p, slacktest.Mention{Channel: bothChan, User: slackKai, Text: slackLine})
	r.press(slackKai, asks.TS, slackAPI)
	r.waitAcks(3)
	p.pass()
	first("on the picked repository", asks, bothChan)
}
