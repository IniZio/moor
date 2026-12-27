package inbound_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A waiting mention starts on Resume only when MayStart passes on the comment as GitHub has it now, and for the person the
// writer's account is linked to. Each refusal names its reason, starts nothing and leaves the mention waiting.
func TestResumeReadsTheCommentAgainAndRefusesWhatMayNotStart(t *testing.T) {
	cases := []struct {
		name  string
		now   func(*domain.Comment) bool
		asker domain.Person
		want  domain.StartReason
	}{
		{"the comment is gone", func(*domain.Comment) bool { return false }, "mia", domain.StartGone},
		{"an edit took the mention out", func(c *domain.Comment) bool { c.Mentions = false; return true }, "mia", domain.StartNoMention},
		{"the writer lost write access", func(c *domain.Comment) bool { c.CanWrite = false; return true }, "mia", domain.StartCannotWrite},
		{"a bot wrote it", func(c *domain.Comment) bool { c.Bot = true; return true }, "mia", domain.StartByBot},
		{"another person asks", func(*domain.Comment) bool { return true }, "ken", domain.StartNotAsker},
	}
	for _, c := range cases {
		w := newMentionWorld(t, mentionCfg)
		in := onIssue(mention("d1", 7, "why does checkout fail?"), 40)
		waiting := w.receive(in).Outcome
		w.linked()
		now := *in.Comment
		if c.now(&now) {
			w.comments[now.ID] = now
		}
		res := w.resumeAs(c.asker, now.ID)
		if res.Reason != c.want || len(res.Tasks) != 0 || len(w.Tasks()) != 0 || w.events["d1"].Outcome != waiting {
			t.Errorf("%s: %+v, %d tasks, stored %q; want reason %d, nothing started and the mention still waiting", c.name, res, len(w.Tasks()), w.events["d1"].Outcome, c.want)
		}
	}
}

func TestResumeOfACommentNoMentionWaitsOnSaysSo(t *testing.T) {
	w := newMentionWorld(t, mentionCfg)
	w.linked()
	in := mention("d1", 7, "why does checkout fail?")
	if res := w.resume(*in.Comment); res.Reason != domain.StartNotWaiting || len(w.Tasks()) != 0 {
		t.Fatalf("%+v, %d tasks; want not waiting and nothing started", res, len(w.Tasks()))
	}
}
