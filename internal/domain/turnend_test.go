package domain_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// logRows builds a task's rows: "p:" a person's line the log told, "a:" the agent's words, "r" a completed reply call,
// "f" a failed one, "b" a completed call of another tool, "T" a turn note, "R" the review note. A message row's id is
// m<seq>. Each row the log told is at minute at[i], 0 for no time.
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
	case s == "r" || s == "f" || s == "b":
		name, status := "mcp__moor__reply", domain.ToolCompleted
		if s == "f" {
			status = domain.ToolFailed
		}
		if s == "b" {
			name = "Bash"
		}
		return domain.KindTool, domain.ToolData{ID: "toolu_" + string(rune('a'+i)), Name: name, Status: status, Ended: when}
	case s[:2] == "p:":
		return domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: s[2:], Source: domain.SourceTranscript, ID: fmt.Sprintf("m%d", i+1), At: when}
	}
	return domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: s[2:], Source: domain.SourceTranscript, ID: fmt.Sprintf("m%d", i+1), At: when}
}

func answerTexts(got []domain.Answer) []string {
	out := []string{}
	for _, a := range got {
		out = append(out, a.Text)
	}
	return out
}

func TestAnswersAreEachSegmentsLastWordsUnlessTheAgentRepliedLast(t *testing.T) {
	for _, c := range []struct {
		name  string
		spec  []string
		at    []int
		after int64
		want  []string
	}{
		{"a reply, then tools, then words", []string{"p:why", "r", "b", "b", "a:the lint fails", "T"}, nil, 0, []string{"the lint fails"}},
		{"a reply as the last tool call, then a closing line", []string{"p:go", "b", "r", "a:Done.", "T"}, nil, 0, nil},
		{"words, then a reply", []string{"p:go", "a:on it", "r", "T"}, nil, 0, nil},
		{"words, a tool, then a reply", []string{"p:go", "a:It passes.", "r", "b", "T"}, nil, 0, nil},
		{"words, then a failed reply", []string{"p:go", "a:x", "f", "T"}, nil, 0, []string{"x"}},
		{"a failed reply", []string{"p:go", "f", "a:done", "T"}, nil, 0, []string{"done"}},
		{"no words", []string{"p:go", "b", "b", "T"}, nil, 0, nil},
		{"one note over two segments", []string{"p:one", "a:One done.", "p:two", "a:Two done.", "T"}, nil, 0, []string{"One done.", "Two done."}},
		{"the next line and words before the note", []string{"p:one", "a:One done.", "p:two", "a:Looking at two.", "T"}, nil, 0, []string{"One done.", "Looking at two."}},
		{"only rows above after", []string{"p:one", "a:One done.", "T", "p:two", "a:Two done.", "T"}, nil, 3, []string{"Two done."}},
		{"a segment begun before after", []string{"p:one", "a:Let me look.", "T", "a:All green.", "T"}, nil, 3, []string{"All green."}},
		{"a row sent again after the next line, in the log's time", []string{"p:one", "a:Let me look.", "T", "p:two", "a:Any time.", "a:All green.", "T"}, []int{1, 2, 0, 5, 6, 3, 0}, 0, []string{"All green.", "Any time."}},
		{"no rows of a log", []string{"T"}, nil, 0, nil},
		{"the review prompt's segment", []string{"p:go", "a:Which key?", "T", "R", "p:review", "a:Reviewed.", "T"}, nil, 0, []string{"Which key?"}},
	} {
		rows := logRows(t, c.spec, c.at)
		got := answerTexts(domain.Answers(rows, c.after, rows[len(rows)-1].Seq))
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAnAnswerIsNamedByItsOwnMessageAndRowsAtOrAfterTheNoteAreNotRead(t *testing.T) {
	rows := logRows(t, []string{"p:go", "a:x", "a:done", "T", "a:later"}, nil)
	got := domain.Answers(rows, 0, 4)
	if len(got) != 1 || got[0] != (domain.Answer{ID: "m3", Text: "done"}) {
		t.Errorf("got %+v, want the last message by its own id", got)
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
