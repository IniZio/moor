package main

import (
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack/slacktest"
)

// A press whose save runs past its limit tells the presser the page's sentence and edits no card; a press that applies
// after it whispers nothing more.
func TestAPressWhoseSaveRunsOutOfTimeWhispersThePagesSentenceAndAnAppliedPressNothing(t *testing.T) {
	t.Parallel()
	h := newProposalRig(t, func(c *config) { c.askLimits.save = 1500 * time.Millisecond })
	ask, card := h.propose(t, fontsWhy, specFonts)
	saves := holdLock(t, h.r.dsn, "LOCK TABLE repo_specs IN SHARE ROW EXCLUSIVE MODE")
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	saves.release()
	want := slacktest.Ephemeral{Channel: shopChan, User: slackKai, ThreadTS: h.root, Text: saveUnknownLine + "."}
	if got := h.whispers(); len(got) != 1 || got[0] != want {
		t.Fatalf("whispers %+v, want %+v", got, want)
	}
	h.unchanged(t, ask, card)
	h.press(t, slackKai, card, valueOf(h.task, ask, "Apply"))
	h.pt.cards.wait()
	if got := h.ask(t, ask.ID); got.Answer != "Apply" || h.specText(t) != specFonts {
		t.Errorf("answer %+v, spec %q; want the second press applied", got, h.specText(t))
	}
	if got := h.whispers(); len(got) != 1 {
		t.Errorf("whispers %+v, want none beside the first", got)
	}
}
