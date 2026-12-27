package domain_test

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// replyRows builds one task's rows in order: kai's GitHub comments, the notes and the agent's replies.
type replyRows struct {
	t    *testing.T
	rows []domain.EventRow
}

func (r *replyRows) add(kind domain.EventKind, data any) {
	r.rows = append(r.rows, rowOf(r.t, int64(len(r.rows)+1), kind, data))
}

// held has kai's comment n stored for the agent, not noted out.
func (r *replyRows) held(n string) {
	r.add(domain.KindMessage, domain.MessageData{
		Role: domain.RolePerson, Text: "comment " + n, Source: domain.SourceTyped, ID: "github-comment-" + n, Held: domain.HeldScreen,
		Origin: &domain.Origin{Surface: "GitHub", Account: "kai", Ref: n, URL: "https://github.com/example-org/shop-web/pull/90#issuecomment-" + n},
	})
}

func (r *replyRows) lineOut(n string) {
	r.add(domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseLineOut, "github-comment-"+n)})
}

func (r *replyRows) replied(n string) {
	to := domain.Origin{Surface: "GitHub", Account: "kai", Ref: n}
	r.add(domain.KindMessage, domain.Replied(domain.Reply{To: to, Key: domain.ReplyKey("github-comment-" + n), Text: "done"}, domain.Posted{At: replyURL(n)}))
}

func (r *replyRows) turn() {
	r.add(domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseTurn, "1")})
}

func replyURL(n string) string {
	return "https://github.com/example-org/shop-web/pull/90#discussion_r" + n
}

func targetRef(m domain.Mentioned) string {
	if to := m.Target(); to != nil {
		return to.Origin.Ref
	}
	return "none"
}

// A mention held while the agent works is not typed to it: once the agent replied in this turn, a second reply has no
// mention to go under and names the reply it already posted.
func TestASecondReplyInATurnDoesNotGoUnderAHeldMention(t *testing.T) {
	r := &replyRows{t: t}
	r.held("7")
	r.lineOut("7")
	r.replied("7")
	r.held("8")
	m := domain.MentionedIn(r.rows)
	if got := targetRef(m); got != "none" {
		t.Errorf("target %s, want none: comment 8 is held", got)
	}
	if m.Answer == nil || m.Answer.Origin.URL != replyURL("7") {
		t.Errorf("answer %+v, want the reply to 7 posted this turn", m.Answer)
	}
}

// The agent can be typed a mention before the portal keeps its line-out note: in a turn with no reply yet, the reply goes
// under the newest open mention.
func TestAReplyInANewTurnGoesUnderAMentionNotNotedOutYet(t *testing.T) {
	r := &replyRows{t: t}
	r.held("7")
	r.lineOut("7")
	r.replied("7")
	r.turn()
	r.held("8")
	if got := targetRef(domain.MentionedIn(r.rows)); got != "8" {
		t.Errorf("target %s, want 8", got)
	}
}

func TestAReplyGoesUnderTheTypedMentionNotOneHeldAfterIt(t *testing.T) {
	r := &replyRows{t: t}
	r.held("7")
	r.lineOut("7")
	r.held("8")
	if got := targetRef(domain.MentionedIn(r.rows)); got != "7" {
		t.Errorf("target %s, want 7", got)
	}
}
