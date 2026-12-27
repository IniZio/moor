package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func threadRow(seq int64, kind domain.EventKind, data any) domain.EventRow {
	b, _ := json.Marshal(data)
	return domain.EventRow{Seq: seq, Kind: kind, Data: b}
}

func threadTurnNote(seq int64, n string) domain.EventRow {
	return threadRow(seq, domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseTurn, n)})
}

func TestAMentionsTurnHasNoTypedLineAndAPortalTurnQuotesItsFirst(t *testing.T) {
	slackLine := domain.MessageData{Role: domain.RolePerson, Text: "fix it", Source: domain.SourceTyped, ID: "slack-1", Origin: &domain.Origin{Surface: domain.SurfaceSlack, Account: "Kai"}}
	rows := []domain.EventRow{
		threadRow(1, domain.KindMessage, slackLine),
		threadTurnNote(2, "1"),
		threadRow(3, domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: "try again?", Source: domain.SourceTyped}),
		threadRow(4, domain.KindMessage, domain.MessageData{Role: domain.RolePerson, By: "mia@example.org", Text: "and the footer", Source: domain.SourceTyped}),
		threadRow(5, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Looking.", Source: domain.SourceTranscript, ID: "a"}),
		threadRow(6, domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "Done.", Source: domain.SourceTranscript, ID: "b"}),
	}
	first := domain.ReadTurn("t1", 1, rows[:2], true)
	if first.Typed != nil || first.Before != 0 || first.Line != "turn-t1-1-0" {
		t.Errorf("first turn %+v, want no typed line, no turn before, and its line named by seq 0", first)
	}
	now := domain.ReadTurn("t1", 1, rows, false)
	if now.Typed == nil || now.Typed.Text != "try again?" || now.Last != "Done." || now.Before != 2 || now.Line != "turn-t1-1-2" || now.Reply != nil {
		t.Errorf("turn in progress %+v, want the first typed line, the last words, and its line named by seq 2", now)
	}
	// The same turn read once it has ended is the same turn: its answer has one name for every try.
	ended := domain.ReadTurn("t1", 1, append(rows, threadTurnNote(7, "2")), true)
	if ended.Line != now.Line || ended.Last != now.Last {
		t.Errorf("ended turn %+v, want the line and words of the turn in progress", ended)
	}
	if got, want := domain.Quote(*now.Typed), "> try again?  — mia@example.org, typed in moor"; got != want {
		t.Errorf("quote %q, want %q", got, want)
	}
}

func TestAQuoteOfSeveralLinesQuotesEachAndNamesTheWriterAtTheEnd(t *testing.T) {
	got := domain.Quote(domain.MessageData{By: "mia@example.org", Text: "one\n\ntwo"})
	if want := "> one\n>\n> two  — mia@example.org, typed in moor"; got != want {
		t.Errorf("quote %q, want %q", got, want)
	}
	long := domain.Quote(domain.MessageData{By: "mia@example.org", Text: strings.Repeat("x", 400)})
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
