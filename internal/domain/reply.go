package domain

import (
	"encoding/json"
	"strconv"
	"strings"
)

// SourceReply is the source of an agent's message row that was posted where a person mentioned the App.
const SourceReply = "reply"

// Reply is what the agent says back where a person mentioned the App. To is the mention's Origin, as its message row
// holds it. Key is ReplyKey of the mention's line: the one name of the reply, so a retry, another replica or the turn's end
// posts it no more than once. More is the task's page, which a text cut short links.
type Reply struct {
	To   Origin
	Key  string
	Text string
	More string
}

// ReplyKey names the reply to the mention whose line id is line.
func ReplyKey(line string) string { return "reply-" + line }

// Replied is the agent's message row of a reply posted at url, by its key.
func Replied(r Reply, url string) MessageData {
	return MessageData{Role: RoleAgent, Text: r.Text, Source: SourceReply, ID: r.Key, Origin: &Origin{Surface: r.To.Surface, Account: "moor", URL: url}}
}

// Mentioned is a task's conversation with the people who mentioned the App, read from its rows. Open are the mentions
// no reply answers yet, oldest first: a reply answers the mention it went under and every mention before it. Typed is the
// newest open mention whose line the agent was typed, nil when no open one is noted out yet.
type Mentioned struct {
	Open  []Mention
	Typed *Mention
	// Answer is the reply to the newest mention when every mention is answered, else the newest reply posted since the
	// last turn ended, nil when there is neither.
	Answer *MessageData
}

// Mention is a person's line written outside moor, and the seq of its row.
type Mention struct {
	MessageData
	Seq int64
}

// MentionedIn reads the mentions of rows.
func MentionedIn(rows []EventRow) Mentioned {
	var all []Mention
	var turnReply *MessageData
	replies := map[string]MessageData{}
	for _, r := range rows {
		var d MessageData
		switch {
		case turnEnded(r):
			turnReply = nil
		case r.Kind != KindMessage || json.Unmarshal(r.Data, &d) != nil:
		case d.Role == RoleAgent && d.Source == SourceReply:
			replies[d.ID], turnReply = d, &d
		case d.Role == RolePerson && d.Origin != nil:
			all = append(all, Mention{MessageData: d, Seq: r.Seq})
		}
	}
	m := mentionsOf(all, replies, LinesOut(rows))
	if m.Answer == nil {
		m.Answer = turnReply
	}
	return m
}

// turnEnded tells whether r is a note that the agent's turn ended.
func turnEnded(r EventRow) bool {
	var n NoteData
	if r.Kind != KindNote || json.Unmarshal(r.Data, &n) != nil {
		return false
	}
	phase, _ := NotePhase(n.Text)
	return phase == PhaseTurn
}

// mentionsOf reads all, oldest first, against the replies by key and the lines typed.
func mentionsOf(all []Mention, replies map[string]MessageData, typed map[string]bool) Mentioned {
	var m Mentioned
	for i := range all {
		if a, ok := replies[ReplyKey(all[i].ID)]; ok {
			m.Open, m.Typed, m.Answer = nil, nil, &a
			continue
		}
		m.Open, m.Answer = append(m.Open, all[i]), nil
		if typed[all[i].ID] {
			m.Typed = &all[i]
		}
	}
	return m
}

// Target is the mention a reply of the agent goes under: the newest it was typed, or, when the portal has noted none out
// yet and the agent has not replied this turn, the newest open one, which the agent was typed before the note was kept.
// Once the agent replied this turn, the note of each mention it was typed is kept, so an open one with no note is held.
// Nil when none is open or every open one is held.
func (m Mentioned) Target() *Mention {
	if m.Typed != nil || len(m.Open) == 0 || m.Answer != nil {
		return m.Typed
	}
	return &m.Open[len(m.Open)-1]
}

// ReplyFailedDetail is the detail of a PhaseReplyFailed note: the line id of the mention the reply was for, ": ", then
// why it was not posted, as a person reads it.
func ReplyFailedDetail(line, why string) string { return line + ": " + why }

// ReadReplyFailed splits the detail of a PhaseReplyFailed note into the mention's line id and why.
func ReadReplyFailed(detail string) (line, why string) {
	line, why, _ = strings.Cut(detail, ": ")
	return line, why
}

// PublishedSince are the versions rows published after the row with seq after, oldest first.
func PublishedSince(rows []EventRow, after int64) []PublishedData {
	var got []PublishedData
	for _, r := range rows {
		var d PublishedData
		if r.Seq > after && r.Kind == KindPublished && json.Unmarshal(r.Data, &d) == nil && d.EntryURL != "" {
			got = append(got, d)
		}
	}
	return got
}

// OutputLinks is one line that links each version, as "[Report v2](url) · [orders.csv v1](url)", empty for none. The
// main output, published with no name, is the result.
func OutputLinks(published []PublishedData) string {
	links := make([]string, 0, len(published))
	for _, p := range published {
		name, rev := p.Output, p.Rev
		if name == "" {
			name, rev = "Result", p.Version
		}
		links = append(links, "["+name+" v"+strconv.Itoa(rev)+"]("+p.EntryURL+")")
	}
	return strings.Join(links, " · ")
}
