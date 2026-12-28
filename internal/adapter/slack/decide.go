package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/domain"
)

// DecideAction is the action id of the Apply and Drop buttons of a proposal's card. A button's value is the task, the
// ask and the answer, as "41/7/Apply", and nothing in it is trusted: the server checks each part against the stored ask.
const DecideAction = "decide_ask"

// sectionTextUnderSlacks3000 is how long the text of a proposal's card may be and still offer its buttons.
const sectionTextUnderSlacks3000 = 2700

// openInMoor is the line of a card that shows no change and no button.
const openInMoor = "Open in moor to read and apply"

// Proposal is the card of a proposal of a task's agent, made from the stored ask. Title and Reason are the agent's words,
// Diff the change as moor computes it, and Lines what applying it reaches, for a task spec. Decidable tells that the
// proposal may be decided on a card at all; the card offers its buttons only when it shows all of that whole. Decided
// ends the card once a person decided, and Keys names the secrets whose values are set in moor at KeysLink. ByKey, when
// set, is the change as one part per key it changes, which the card shows in place of Diff.
type Proposal struct {
	Task      domain.TaskID
	Ask       int64
	Title     string
	Reason    string
	Diff      []domain.DiffLine
	ByKey     []domain.KeyDiff
	Lines     []string
	Link      string
	Decidable bool
	Decided   string
	Keys      []string
	KeysLink  string
}

// Buttons tells whether the card offers Apply and Drop: only when the proposal may be decided here and the change fits.
func (p Proposal) Buttons() bool {
	return p.Decidable && p.Decided == "" && len(p.whole()) <= sectionTextUnderSlacks3000 && len(p.said()) <= sectionTextUnderSlacks3000
}

// line is the card's notification text: the title.
func (p Proposal) line() string { return "Proposal: " + literal(oneLine(shown(p.Title))) }

// label is moor's own line of the card, apart from the agent's words: who decided, or that the agent proposes.
func (p Proposal) label() string {
	if p.Decided != "" {
		return "*Proposal* · " + literal(p.Decided)
	}
	return "*Proposal from the agent:*"
}

// words are said, cut to fit a section on a rune boundary and marked so; a card with its words cut offers no button
// and links to moor, which shows them whole.
func (p Proposal) words() string {
	s := p.said()
	if len(s) <= sectionTextUnderSlacks3000 {
		return s
	}
	n := sectionTextUnderSlacks3000 - len(wordsCut)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + wordsCut
}

const wordsCut = " … (cut, read it whole in moor)"

// said are the agent's title and reason as written, shown as plain text so no styling in them takes effect.
func (p Proposal) said() string {
	title := shown(strings.TrimSpace(p.Title))
	if p.Decided != "" {
		return oneLine(title)
	}
	if reason := shown(strings.TrimSpace(p.Reason)); reason != "" {
		return title + "\n" + reason
	}
	return title
}

// shown is s without the bidirectional controls, which reorder text for its reader. Joiners stay, so an emoji family
// and Persian words show whole.
func shown(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') || r == '\u200e' || r == '\u200f' || r == '\u061c' {
			return -1
		}
		return r
	}, s)
}

// whole is the change: the diff in a code block, or each key's part under its name, and the lines it reaches.
func (p Proposal) whole() string {
	var b strings.Builder
	if p.ByKey == nil {
		writeDiff(&b, p.Diff)
	}
	for i, part := range p.ByKey {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("*" + escape(cmpOr(part.Key, "before the first key")) + "*\n")
		writeDiff(&b, part.Diff)
	}
	for _, l := range p.Lines {
		b.WriteString("\n" + escape(l))
	}
	return b.String()
}

// writeDiff writes diff in a code block, each line marked as kept, added or removed.
func writeDiff(b *strings.Builder, diff []domain.DiffLine) {
	b.WriteString("```\n")
	for _, l := range diff {
		b.WriteString(diffMark[l.Kind] + literal(l.Text) + "\n")
	}
	b.WriteString("```")
}

var diffMark = map[domain.DiffKind]string{domain.DiffSame: "  ", domain.DiffAdded: "+ ", domain.DiffRemoved: "- "}

// literal is text from an agent or a diff as Slack shows it as written: &, < and > escaped, as Slack's mrkdwn asks, so
// it pings nobody and forges no link, and a zero-width space after each backtick, so it opens or closes no code block.
func literal(s string) string { return strings.ReplaceAll(escape(s), "`", "`\u200b") }

// rest is the card's last section: the change while it may be decided here, the link to moor while it may not, and
// once applied where the values of new secrets are set.
func (p Proposal) rest() string {
	switch {
	case p.Decided != "":
		if len(p.Keys) > 0 && p.KeysLink != "" {
			return "Set the value of " + escape(strings.Join(p.Keys, ", ")) + " in moor: <" + p.KeysLink + "|Keys>"
		}
		return ""
	case p.Buttons():
		return p.whole()
	}
	return "<" + p.Link + "|" + openInMoor + ">"
}

type proposalBlock struct {
	Type     string         `json:"type"`
	BlockID  string         `json:"block_id,omitempty"`
	Text     *proposalText  `json:"text,omitempty"`
	Elements []decideButton `json:"elements,omitempty"`
}

// proposalText is mrkdwn that Slack shows as written, verbatim, so it turns no name or address into a mention or a
// link, or plain text, which Slack styles in no way, with no emoji code turned into a picture.
type proposalText struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Verbatim bool   `json:"verbatim,omitempty"`
	Emoji    *bool  `json:"emoji,omitempty"`
}

func mrkdwnSection(s string) proposalBlock {
	return proposalBlock{Type: "section", Text: &proposalText{Type: "mrkdwn", Text: s, Verbatim: true}}
}

func plainSection(s string) proposalBlock {
	no := false
	return proposalBlock{Type: "section", Text: &proposalText{Type: "plain_text", Text: s, Emoji: &no}}
}

type decideButton struct {
	Type     string `json:"type"`
	Text     *text  `json:"text"`
	ActionID string `json:"action_id"`
	Value    string `json:"value"`
	Style    string `json:"style,omitempty"`
}

// blocks are moor's line, the agent's words apart in plain text, then the change or the link, then the buttons.
func (p Proposal) blocks() []proposalBlock {
	blocks := []proposalBlock{mrkdwnSection(p.label()), plainSection(p.words())}
	if rest := p.rest(); rest != "" {
		blocks = append(blocks, mrkdwnSection(rest))
	}
	if !p.Buttons() {
		return blocks
	}
	value := string(p.Task) + "/" + strconv.FormatInt(p.Ask, 10) + "/"
	return append(blocks, proposalBlock{Type: "actions", BlockID: "decide", Elements: []decideButton{
		{Type: "button", Text: &text{Type: "plain_text", Text: domain.ApplyAnswer}, ActionID: DecideAction + ":apply", Value: value + domain.ApplyAnswer, Style: "primary"},
		{Type: "button", Text: &text{Type: "plain_text", Text: domain.DropAnswer}, ActionID: DecideAction + ":drop", Value: value + domain.DropAnswer},
	}})
}

// PostProposal posts the card in the thread and gives its timestamp.
func (p *Poster) PostProposal(ctx context.Context, at Place, c Proposal) (string, error) {
	var out struct {
		TS string `json:"ts"`
	}
	err := p.call(ctx, "chat.postMessage", map[string]any{"channel": at.Channel, "thread_ts": at.Thread, "text": c.line(), "blocks": c.blocks()}, &out)
	if err == nil && out.TS == "" {
		err = failed("Slack gave no timestamp", &callError{method: "chat.postMessage", code: "no ts in the answer"})
	}
	return out.TS, err
}

// EditProposal makes the message at ts the card c.
func (p *Poster) EditProposal(ctx context.Context, at Place, ts string, c Proposal) error {
	return p.call(ctx, "chat.update", map[string]any{"channel": at.Channel, "ts": ts, "text": c.line(), "blocks": c.blocks()}, nil)
}

// Decide is a press of Apply or Drop as Slack sent it. Task, Ask and Answer are what the button's value claims; Person
// is the presser's email when Slack shows one that counts, and Refused why it does not.
type Decide struct {
	Team    string
	At      Place
	Message string
	User    string
	Task    domain.TaskID
	Ask     int64
	Answer  string
	Person  domain.Person
	Refused string
}

// Thread is the key of the thread the press was made in, as Said.Thread writes it.
func (d Decide) Thread() string { return d.Team + "/" + d.At.Channel + "/" + d.At.Thread }

func isDecide(a action) bool { return strings.HasPrefix(a.ActionID, DecideAction) }

// ReadDecide reads a press of a proposal's button, with the presser looked up, and false for any other envelope.
func (r *Reader) ReadDecide(ctx context.Context, env Envelope) (Decide, bool, error) {
	var p press
	if env.Type != typeInteractive || json.Unmarshal(env.Payload, &p) != nil || p.Type != typeBlockActions {
		return Decide{}, false, nil
	}
	i := slices.IndexFunc(p.Actions, isDecide)
	if i < 0 {
		return Decide{}, false, nil
	}
	if err := p.checked(); err != nil {
		return Decide{}, false, fmt.Errorf("read a press of a proposal: %w", err)
	}
	d := decideOf(p, p.Actions[i].Value)
	api, err := r.api(ctx)
	if err != nil {
		return d, true, err
	}
	act, err := api.actorIn(ctx, p.where())
	if err != nil {
		return d, true, err
	}
	d.Refused, d.Person = act.refusal(), act.person()
	return d, true, nil
}

func decideOf(p press, value string) Decide {
	d := Decide{Team: p.team(), At: Place{Channel: p.channel(), Thread: cmpOr(p.Message.ThreadTS, p.Container.MessageTS)}, Message: p.Container.MessageTS, User: p.User.ID}
	parts := strings.Split(value, "/")
	if len(parts) == 3 {
		d.Task, d.Answer = domain.TaskID(parts[0]), parts[2]
		d.Ask, _ = strconv.ParseInt(parts[1], 10, 64)
	}
	return d
}
