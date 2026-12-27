package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func threadRow(seq int64, kind domain.EventKind, data any) domain.EventRow {
	b, _ := json.Marshal(data)
	return domain.EventRow{Task: "t1", Seq: seq, Kind: kind, Data: b}
}

// newestTurnRows are the rows of rows below before that TurnRow keeps, newest first, as TurnRows reads them.
func newestTurnRows(rows []domain.EventRow, before int64) []domain.EventRow {
	var out []domain.EventRow
	for i := len(rows) - 1; i >= 0; i-- {
		if (before == 0 || rows[i].Seq < before) && domain.TurnRow(rows[i]) {
			out = append(out, rows[i])
		}
	}
	return out
}

func typedRow(seq int64, text string) domain.EventRow {
	return threadRow(seq, domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: text, Source: domain.SourceTyped})
}

func echoRow(seq int64, text string) domain.EventRow {
	return threadRow(seq, domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript, ID: "log-" + text})
}

func noteRow(seq int64, phase, detail string) domain.EventRow {
	return threadRow(seq, domain.KindNote, domain.NoteData{Text: domain.NoteText(phase, detail)})
}

// The reply tool reads the line typed in moor before the log's copy of it lands, and the turn's end reads the copy after
// the turn note before it: both name the one answer of the turn, even when the line landed before that note.
func TestTheReplyAndTheTurnsEndNameTheLineThatBeganTheTurn(t *testing.T) {
	rows := []domain.EventRow{
		typedRow(1, "first?"),
		echoRow(2, "first?"),
		threadRow(3, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "One done.", Source: domain.SourceTranscript, ID: "a"}),
		typedRow(4, "second?"),
	}
	now := domain.BeganTurn("t1", newestTurnRows(rows, 0), false, 0)
	if now.Line != "t1-4" || now.Typed == nil || now.Typed.Text != "second?" {
		t.Errorf("turn going on %+v, want the line typed second", now)
	}
	rows = append(rows, noteRow(5, domain.PhaseTurn, "1"))
	first := domain.BeganTurn("t1", newestTurnRows(rows, 5), true, 0)
	if first.Line != "t1-1" || first.Typed == nil || first.Typed.Text != "first?" {
		t.Errorf("first turn %+v, want the line typed first: the second landed before its note", first)
	}
	rows = append(rows, echoRow(6, "second?"), noteRow(7, domain.PhaseTurn, "2"))
	if second := domain.BeganTurn("t1", newestTurnRows(rows, 7), true, 5); second.Line != now.Line {
		t.Errorf("second turn %+v, want the name the reply gave it, %q", second, now.Line)
	}
}

// A mention is named by its own id, a held line once its note says it went in, and a line only the log tells by its copy.
func TestEachKindOfLineNamesItsTurn(t *testing.T) {
	mention := domain.MessageData{Role: domain.RolePerson, Text: "fix it", Source: domain.SourceTyped, ID: "slack-1", Held: domain.HeldScreen, Origin: &domain.Origin{Surface: domain.SurfaceSlack, Account: "Kai"}}
	held := domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: "and the footer", Source: domain.SourceTyped, ID: "line-9", Held: domain.HeldScreen}
	rows := []domain.EventRow{threadRow(1, domain.KindMessage, mention), noteRow(2, domain.PhaseLineOut, "slack-1")}
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 0), false, 0); b.Line != "slack-1" || b.Mention == nil || b.Typed != nil {
		t.Errorf("mention turn %+v, want the mention's id", b)
	}
	rows = append(rows, threadRow(3, domain.KindMessage, held))
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 0), false, 0); b.Line != "slack-1" {
		t.Errorf("turn %+v, want the mention's still: the held line has not gone in", b)
	}
	rows = append(rows, noteRow(4, domain.PhaseLineOut, "line-9"))
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 0), false, 0); b.Line != "t1-line-9" || b.Typed == nil || b.Seq != 4 {
		t.Errorf("held turn %+v, want the held line, from its note", b)
	}
	rows = append(rows, echoRow(5, "Answer to your question: yes"))
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 0), false, 0); b.Line != "t1-log-Answer to your question: yes" || b.Typed != nil {
		t.Errorf("ask turn %+v, want the copy's own name", b)
	}
	if b := domain.BeganTurn("t1", nil, false, 0); b.Line != "t1-0" {
		t.Errorf("turn of no line %+v, want t1-0", b)
	}
}

func TestAReviewTurnIsTheOneTheReviewPromptBegan(t *testing.T) {
	task := domain.Task{ReviewPrompt: "Check the result.\n"}
	rows := []domain.EventRow{typedRow(1, "fix it"), echoRow(2, "fix it"), noteRow(3, domain.PhaseTurn, "1"), echoRow(4, "Check the result."), noteRow(5, domain.PhaseTurn, "2")}
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 5), true, 3); !b.Reviews(task) {
		t.Errorf("turn %+v, want the review turn", b)
	}
	if b := domain.BeganTurn("t1", newestTurnRows(rows, 3), true, 0); b.Reviews(task) || b.Reviews(domain.Task{}) {
		t.Errorf("turn %+v, want no review turn", b)
	}
}

// Every surface but Slack gets nothing the agent did not pass to the reply tool: a GitHub pull request may be public, and
// a surface added later fails closed.
func TestOnlyAChatThreadTakesWhatTheAgentDidNotPassToReply(t *testing.T) {
	typed := &domain.MessageData{By: "mia@example.org", Text: "the secret is DB_PASSWORD"}
	for _, surface := range []string{domain.SurfaceSlack, domain.SurfaceGitHub, "GitHub", "", "Teams", "slack"} {
		u := domain.UnaskedAt(domain.Origin{Surface: surface}, typed, "proxy refused host internal.corp")
		got := u.Quote() != "" || u.Last() != ""
		if want := surface == domain.SurfaceSlack; got != want {
			t.Errorf("surface %q: quote %q, last %q, want them only on Slack", surface, u.Quote(), u.Last())
		}
		r := domain.Reply{To: domain.Origin{Surface: surface}, Unasked: u}
		if got, want := r.Full() != "", surface == domain.SurfaceSlack; got != want {
			t.Errorf("surface %q: a reply of no words reads %q", surface, r.Full())
		}
	}
	if (domain.Reply{}).Unasked != (domain.Unasked{}) {
		t.Error("a reply made by hand carries something unasked")
	}
}

func TestAQuoteAndLastWordsPingNobody(t *testing.T) {
	text := "<!channel> & <!here> <@U1> <https://evil.example|x>\n> leading"
	u := domain.UnaskedAt(domain.Origin{Surface: domain.SurfaceSlack}, &domain.MessageData{By: "mia@example.org", Text: text}, text)
	escaped := "&lt;!channel&gt; &amp; &lt;!here&gt; &lt;@U1&gt; &lt;https://evil.example|x&gt;"
	if want := "> " + escaped + "\n> &gt; leading  — mia@example.org, typed in moor"; u.Quote() != want {
		t.Errorf("quote %q, want %q", u.Quote(), want)
	}
	if want := escaped + "\n&gt; leading"; u.Last() != want {
		t.Errorf("last words %q, want %q", u.Last(), want)
	}
}

func TestAQuoteOfSeveralLinesQuotesEachAndNamesTheWriterAtTheEnd(t *testing.T) {
	slack := domain.Origin{Surface: domain.SurfaceSlack}
	got := domain.UnaskedAt(slack, &domain.MessageData{By: "mia@example.org", Text: "one\n\ntwo"}, "").Quote()
	if want := "> one\n>\n> two  — mia@example.org, typed in moor"; got != want {
		t.Errorf("quote %q, want %q", got, want)
	}
	long := domain.UnaskedAt(slack, &domain.MessageData{By: "mia@example.org", Text: strings.Repeat("x", 400)}, "").Quote()
	if want := strings.Repeat("x", 300) + "…  — mia@example.org, typed in moor"; long != "> "+want {
		t.Errorf("long quote %q, want it cut at 300 characters", long)
	}
}

func TestOnlyASlackThreadHasARoot(t *testing.T) {
	slack := domain.Thread{Line: &domain.MessageData{Origin: &domain.Origin{Surface: domain.SurfaceSlack, Ref: "C1/1.0/1.0"}}}
	pull := domain.Thread{Line: &domain.MessageData{Origin: &domain.Origin{Surface: domain.SurfaceGitHub, Ref: "7"}}}
	if r := slack.Root(); r == nil || r.Ref != "C1/1.0/1.0" {
		t.Errorf("slack root %+v, want the first line's origin", r)
	}
	if r := pull.Root(); r != nil {
		t.Errorf("GitHub root %+v, want none: a pull request may be public", r)
	}
	if r := (domain.Thread{}).Root(); r != nil {
		t.Errorf("root of a thread with no line %+v, want none", r)
	}
}
