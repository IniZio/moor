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

// Mentioned is a task's conversation with the people who mentioned the App, read from its rows: Open are the mentions
// typed to the agent since its newest reply, oldest first, and Newest the newest mention typed, open or not, at row At.
type Mentioned struct {
	Open   []MessageData
	Newest *MessageData
	At     int64
	// Answer is the reply to Newest, when one was posted.
	Answer *MessageData
}

// MentionedIn reads the mentions of rows. A mention held and not typed yet is not open: the agent has not read it.
func MentionedIn(rows []EventRow) Mentioned {
	out := LinesOut(rows)
	var m Mentioned
	replies := map[string]MessageData{}
	for _, r := range rows {
		var d MessageData
		if r.Kind == KindMessage && json.Unmarshal(r.Data, &d) == nil {
			m.take(r.Seq, d, out, replies)
		}
	}
	m.Answer = answerTo(m.Newest, replies)
	return m
}

// take reads one message row at seq: a reply closes the mentions before it, and a mention typed to the agent opens.
func (m *Mentioned) take(seq int64, d MessageData, typed map[string]bool, replies map[string]MessageData) {
	if d.Role == RoleAgent && d.Source == SourceReply {
		replies[d.ID] = d
		m.Open = nil
	} else if d.Role == RolePerson && d.Origin != nil && typed[d.ID] {
		m.Open = append(m.Open, d)
		m.Newest, m.At = &d, seq
	}
}

func answerTo(mention *MessageData, replies map[string]MessageData) *MessageData {
	if mention == nil {
		return nil
	}
	if a, ok := replies[ReplyKey(mention.ID)]; ok {
		return &a
	}
	return nil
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
