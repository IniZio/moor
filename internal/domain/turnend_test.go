package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// logRows builds a task's rows: "p:" a person's line the log told, "a:" the agent's words, "r" a completed reply call,
// "f" a failed one, "T" a turn note, "R" the review note. Each row the log told is at minute at[i], 0 for no time.
func logRows(t *testing.T, spec []string, at []int) []domain.EventRow {
	t.Helper()
	var rows []domain.EventRow
	for i, s := range spec {
		var when time.Time
		if at != nil && at[i] > 0 {
			when = time.Date(2026, 12, 27, 9, at[i], 0, 0, time.UTC)
		}
		kind, data := logRowOf(s, i, when)
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, domain.EventRow{Seq: int64(i + 1), Kind: kind, Data: b})
	}
	return rows
}

func logRowOf(s string, i int, when time.Time) (domain.EventKind, any) {
	switch {
	case s == "T":
		return domain.KindNote, domain.NoteData{Text: domain.NoteText(domain.PhaseTurn, "n")}
	case s == "R":
		return domain.KindNote, domain.NoteData{Text: domain.PhaseReview}
	case s == "r" || s == "f":
		status := domain.ToolCompleted
		if s == "f" {
			status = domain.ToolFailed
		}
		return domain.KindTool, domain.ToolData{ID: "toolu_" + string(rune('a'+i)), Name: "mcp__moor__reply", Status: status, Ended: when}
	case s[:2] == "p:":
		return domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: s[2:], Source: domain.SourceTranscript, At: when}
	}
	return domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: s[2:], Source: domain.SourceTranscript, At: when}
}

func TestEndOfTurnReadsTheStretchOfItsLastWords(t *testing.T) {
	for _, c := range []struct {
		name    string
		spec    []string
		at      []int
		prev    int64
		end     int64
		last    string
		replied bool
	}{
		{"a reply, then words", []string{"p:go", "r", "a:done", "T"}, nil, 0, 4, "done", true},
		{"words, then a reply", []string{"p:go", "a:on it", "r", "T"}, nil, 0, 4, "on it", true},
		{"no reply", []string{"p:go", "a:done", "T"}, nil, 0, 3, "done", false},
		{"a failed reply", []string{"p:go", "f", "a:done", "T"}, nil, 0, 4, "done", false},
		{"the next turn's line and reply told before this note", []string{"p:one", "a:one done", "p:two", "r", "T"}, nil, 0, 5, "one done", false},
		{"that next turn, after its own note", []string{"p:one", "a:one done", "p:two", "r", "T", "a:two done", "T"}, nil, 5, 7, "two done", false},
		{"a reply before the line that began the turn", []string{"T", "r", "p:two", "a:two done", "T"}, nil, 1, 5, "two done", false},
		{"rows of the turn before sent late, in the log's time", []string{"T", "p:two", "a:two done", "p:one", "r", "a:one done", "T"}, []int{0, 5, 6, 1, 2, 3, 0}, 1, 7, "two done", false},
		{"a row on the note is no row of the turn", []string{"T", "r", "T", "a:x", "T"}, nil, 1, 3, "", true},
	} {
		got := domain.EndOfTurn(logRows(t, c.spec, c.at), c.prev, c.end)
		if got.Last != c.last || got.Replied != c.replied || got.Review {
			t.Errorf("%s: got %+v, want last %q replied %v", c.name, got, c.last, c.replied)
		}
	}
}

func TestEndOfTurnSaysTheReviewTurn(t *testing.T) {
	rows := logRows(t, []string{"a:q?", "T", "R", "p:review", "a:ok", "T"}, nil)
	if domain.EndOfTurn(rows, 0, 2).Review || !domain.EndOfTurn(rows, 2, 6).Review {
		t.Error("only the turn after the review note is the review turn")
	}
}

func TestOnlyASlackThreadHasARootAndTakesUnaskedWords(t *testing.T) {
	slack := domain.Origin{Surface: domain.SurfaceSlack}
	gh := domain.Origin{Surface: "GitHub"}
	if domain.UnaskedAt(gh, "x").Words() != "" || domain.UnaskedAt(slack, "a -> b").Words() != "a -> b" {
		t.Error("unasked words reach only Slack, as they are")
	}
	if (domain.Thread{Line: &domain.MessageData{Origin: &gh}}).Root() != nil || (domain.Thread{Line: &domain.MessageData{Origin: &slack}}).Root() == nil {
		t.Error("only a Slack thread has a root")
	}
}

func TestAskedIsOnlyWhatTheAgentPassed(t *testing.T) {
	r := domain.Reply{To: domain.Origin{Surface: "GitHub"}, Links: "[R](u)", Unasked: domain.UnaskedAt(domain.Origin{Surface: domain.SurfaceSlack}, "secret")}
	if r.Asked() != "[R](u)" || r.Full() != "secret\n\n[R](u)" {
		t.Errorf("asked %q full %q", r.Asked(), r.Full())
	}
}
