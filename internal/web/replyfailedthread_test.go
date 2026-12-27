package web

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A reply that was not posted says so under the mention it was for, in the thread, until a reply to it is posted.
func TestAReplyNotPostedShowsUnderItsMentionUntilOneIs(t *testing.T) {
	const why = "The reply to kai on GitHub was not posted: GitHub has no such comment or pull request now: it may have been deleted"
	s := new(script)
	s.add(sec(1), domain.KindMessage, mentionLine("7", "@moor-app why this line?"))
	s.add(sec(2), domain.KindMessage, mentionLine("8", "@moor-app and this one?"))
	s.note(sec(3), domain.PhaseReplyFailed, domain.ReplyFailedDetail("github-comment-7", why))
	th := threadWith(domain.Task{State: domain.Running}, nil, s.rows, nil, "")
	if notes := personNotes(th); len(notes) != 2 || notes[0] != why || notes[1] != "" {
		t.Fatalf("the notes under the mentions are %q, want the reason under the first only", notes)
	}
	s.add(sec(4), domain.KindMessage, domain.Replied(domain.Reply{Key: domain.ReplyKey("github-comment-7"), Text: "Because."}, domain.Posted{At: "https://github.com/x#issuecomment-9"}))
	th = threadWith(domain.Task{State: domain.Running}, nil, s.rows, nil, "")
	if notes := personNotes(th); len(notes) != 2 || notes[0] != "" {
		t.Errorf("after the reply was posted the notes are %q, want none", notes)
	}
}

// A mention typed while the agent works is folded with the turn's work, but one whose reply was not posted stays in the
// open, so a person sees why without opening the fold.
func TestAMentionWhoseReplyWasNotPostedStaysOutOfTheFold(t *testing.T) {
	const why = "The reply to kai on GitHub was not posted: GitHub answered 500"
	s := new(script)
	s.add(sec(1), domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "Mia", Text: "fix the build", Source: domain.SourceTyped})
	s.add(sec(2), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Looking.", Source: domain.SourceTranscript, ID: "a1"})
	s.add(sec(3), domain.KindMessage, mentionLine("7", "@moor-app and the docs?"))
	s.add(sec(4), domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Docs updated.", Source: domain.SourceTranscript, ID: "a2"})
	s.note(sec(5), domain.PhaseReplyFailed, domain.ReplyFailedDetail("github-comment-7", why))
	th := threadWith(domain.Task{State: domain.Running}, nil, s.rows, nil, "")
	var open []string
	for _, it := range th.Items {
		if it.Kind == itemPerson {
			open = append(open, it.Note)
		}
	}
	if len(open) != 2 || open[1] != why {
		t.Errorf("the notes of the person lines in the open are %q, want the mention's reason among them; items %+v", open, th.Items)
	}
}

func mentionLine(ref, text string) domain.MessageData {
	return domain.MessageData{
		Role: domain.RolePerson, Text: text, Source: domain.SourceTyped, ID: "github-comment-" + ref,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: ref, URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-" + ref},
	}
}

func personNotes(th thread) []string {
	var notes []string
	th.walk(func(it threadItem) {
		if it.Kind == itemPerson {
			notes = append(notes, it.Note)
		}
	})
	return notes
}
