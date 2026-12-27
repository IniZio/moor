package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A reply posted somewhere other than asked says so under it in the thread.
func TestAReplyRowShowsItsNote(t *testing.T) {
	const sentence = "The Slack message it answers was deleted, so the reply went to the channel."
	s := new(script)
	s.add(sec(1), domain.KindMessage, mentionLine("7", "@moor-app why this line?"))
	rep := domain.Reply{Key: domain.ReplyKey("github-comment-7"), Text: "Because.", To: domain.Origin{Surface: "Slack"}}
	s.add(sec(2), domain.KindMessage, domain.Replied(rep, domain.Posted{At: "https://x.slack.com/archives/C1/p1", Moved: "the Slack message it answers was deleted, so the reply went to the channel"}))
	th := threadWith(domain.Task{State: domain.Running}, nil, s.rows, nil, "")
	var notes []string
	th.walk(func(it threadItem) {
		if it.Kind == itemAgent {
			notes = append(notes, it.Note)
		}
	})
	if len(notes) != 1 || notes[0] != sentence {
		t.Errorf("the agent rows' notes are %q, want %q", notes, sentence)
	}
}
