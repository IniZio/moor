package domain

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SourceReply is the source of an agent's message row that was posted where a person mentioned the App.
const SourceReply = "reply"

// Reply is what the agent says back where a person mentioned the App. To is the mention's Origin, as its message row
// holds it. Key is ReplyKey of the mention's line: the one name of the reply, so a retry, another replica or the turn's end
// posts it no more than once. Text is the agent's words and Links the line of outputs that follows them, which a text cut
// short keeps. More is the task's page, which a text cut short links.
type Reply struct {
	To    Origin
	Key   string
	Text  string
	Links string
	More  string
	// Unasked is what the agent did not pass to the reply tool that the post carries: a quote that opens it, no part of
	// the agent's row, and the last words that stand for Text when the agent gave none.
	Unasked Unasked
}

// Words are the agent's words: what it passed to the reply tool, else its last words of the turn.
func (r Reply) Words() string {
	if r.Text != "" {
		return r.Text
	}
	return r.Unasked.Last()
}

// Full is the reply as it reads whole: the words, then the links.
func (r Reply) Full() string {
	words := r.Words()
	if words == "" || r.Links == "" {
		return words + r.Links
	}
	return words + "\n\n" + r.Links
}

// Posted is where a reply landed and what a person must know about how. At is its address. Earlier is why an earlier
// try's post of it may be in the thread already, empty when there was none: that try claimed it and was never confirmed.
// Moved is why it is not where it was asked to go, empty when it is. Before says nothing was posted now: an earlier try
// posted the reply of this key at At.
type Posted struct {
	At      string
	Earlier string
	Moved   string
	Before  bool
}

// Notes are the sentences a person reads under the posted reply: where it went, then an earlier try that may be there.
func (p Posted) Notes() string {
	var out []string
	for _, s := range []string{p.Moved, p.Earlier} {
		if s != "" {
			out = append(out, Sentence(s))
		}
	}
	return strings.Join(out, " ")
}

// Sentence is a reason as a sentence: its first letter upper case, a full stop at its end.
func Sentence(why string) string {
	if why == "" {
		return ""
	}
	return strings.ToUpper(why[:1]) + strings.TrimSuffix(why[1:], ".") + "."
}

// ErrReplyHeld is a reply that an earlier try holds by its key: one being posted now, or one the surface may have posted
// without saying so. It is posted no more, and the try that lost it left the row that says so.
var ErrReplyHeld = errors.New("the reply is held by an earlier try")

// ClaimState is how far the one try that claimed a key got: a reply's, or the message a thread keeps for its status.
type ClaimState uint8

const (
	// ClaimWon is this try's own claim: it posts.
	ClaimWon ClaimState = iota + 1
	// ClaimTakenOver is this try's own claim, taken from a stale one: it posts, and the stale try's post may be there.
	ClaimTakenOver
	// ClaimPosting is another try's claim, posting now.
	ClaimPosting
	// ClaimStale is another try's claim never confirmed within ClaimStaleAfter: its holder died between claim and post.
	ClaimStale
	// ClaimPosted is a reply posted at At.
	ClaimPosted
	// ClaimLost is a post the surface took or not without saying: never posted again.
	ClaimLost
)

// ClaimStaleAfter is how long a reply's claim waits for its post to be confirmed before a later try may take it over. A
// live holder's post ends well within it, as the surface's client times out sooner.
const ClaimStaleAfter = 2 * time.Minute

// ClaimLostMark is what a claim's row holds for a lost post, beside empty until it is confirmed and the address once
// posted.
const ClaimLostMark = "lost"

// Claim is the claim a try found on a key, and where its message is once posted.
type Claim struct {
	State ClaimState
	At    string
}

// ClaimRow is a claim as its row keeps it: At is empty until the post is confirmed, then where the message is, or
// ClaimLostMark for a post the surface may have taken. ClaimedAt is when its holder claimed it. An empty At means a post
// in flight only while the claim is younger than its holder's post can take; older, its holder died. ReadAt is the
// database's clock when the row was read, which tells the claim's age whatever the clock of the portal that reads it.
type ClaimRow struct {
	At        string
	ClaimedAt time.Time
	ReadAt    time.Time
}

// Claim is the reply's claim another try left in r, as a try finds it at now.
func (r ClaimRow) Claim(now time.Time) Claim { return r.Within(now, ClaimStaleAfter) }

// Within is the claim another try left in r, as a try finds it at now, for a holder whose post ends within bound.
func (r ClaimRow) Within(now time.Time, bound time.Duration) Claim {
	switch {
	case r.At == ClaimLostMark:
		return Claim{State: ClaimLost}
	case r.At != "":
		return Claim{State: ClaimPosted, At: r.At}
	case now.Sub(r.ClaimedAt) >= bound:
		return Claim{State: ClaimStale}
	}
	return Claim{State: ClaimPosting}
}

// ReplyKey names the answer of the turn that the line with id line began, as TurnBegin.Line names it: a mention's id for
// a mention, so the reply to it and the turn it began have one claim.
func ReplyKey(line string) string { return "reply-" + line }

// Replied is the agent's message row of a reply posted at p, by its key.
func Replied(r Reply, p Posted) MessageData {
	return MessageData{Role: RoleAgent, Text: r.Full(), Source: SourceReply, ID: r.Key, Note: p.Notes(), Origin: &Origin{Surface: r.To.Surface, Account: "moor", URL: p.At}}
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
//
// The rule for a task that has a chat thread (a threads row names the task and its first line was written in Slack): each
// turn gets at most one answer in the thread, under the claim ReplyKey(TurnBegin.Line) of the line that began the turn, so
// a retry, another replica and the turn's end post it once. A turn a mention began is answered under that mention, as
// above. A turn anything else began (an ask's answer, a line typed in the portal, a line moor typed) is answered at the
// thread's root, the typed line quoted above it. A turn that ends with no reply call has its last agent message posted
// under the same claim. A second reply in a turn finds the claim taken and posts nothing. What the agent did not pass to
// the reply tool goes only to a chat thread (see UnaskedAt). A task with no thread, and a thread on GitHub, whose pull
// request may be public, keep the rule above and nothing else: Target is nil there for a turn no mention began.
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
