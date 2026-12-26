package slacktest

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// maxMarkdown is the longest markdown_text a message takes, in characters.
const maxMarkdown = 12000

var (
	reactionName = regexp.MustCompile("^[a-z0-9_+'-]+(::skin-tone-[2-6])?$")
	timestamp    = regexp.MustCompile(`^\d+\.\d+$`)
)

// body is the text and blocks of a message, as a post or an edit carries them.
type body struct{ text, markdown, blocks string }

// readBody reads text, markdown_text and blocks, refusing a markdown_text beside either of the others or past its limit.
func readBody(a args) (body, error) {
	b := body{text: a.str("text"), markdown: a.str("markdown_text")}
	var err error
	if b.blocks, err = a.blocks(); err != nil {
		return body{}, err
	}
	if b.markdown != "" && (b.text != "" || b.blocks != "") {
		return body{}, fail("markdown_text_conflict")
	}
	if len([]rune(b.markdown)) > maxMarkdown {
		return body{}, fail("msg_too_long")
	}
	return b, nil
}

func (b body) empty() bool { return b.text == "" && b.markdown == "" && b.blocks == "" }

// channelOf finds the channel an argument names, as the bot can see it.
func (f *Fake) channelOf(a args, name string) (Channel, error) {
	if !a.has(name) {
		return Channel{}, missing(name)
	}
	c, ok := f.channels[a.str(name)]
	if !ok || !f.botSees(c) {
		return Channel{}, fail("channel_not_found")
	}
	return c, nil
}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

func (f *Fake) botSees(c Channel) bool {
	return !c.Private || len(c.Members) == 0 || slices.Contains(c.Members, BotUserID)
}

// postMessage is chat.postMessage: a message of the bot's, in a thread when thread_ts is given.
func (f *Fake) postMessage(a args) (map[string]any, error) {
	c, err := f.channelOf(a, "channel")
	if err != nil {
		return nil, err
	}
	b, err := readBody(a)
	if err != nil {
		return nil, err
	}
	if b.empty() {
		return nil, fail("no_text")
	}
	if c.Archived {
		return nil, fail("is_archived")
	}
	m := Message{Channel: c.ID, TS: f.nextTS(), ThreadTS: a.str("thread_ts"), User: BotUserID, BotID: BotID, Text: b.text, MarkdownText: b.markdown, Blocks: b.blocks}
	f.messages = append(f.messages, m)
	f.sendMessageEvent(m)
	return map[string]any{"channel": c.ID, "ts": m.TS, "message": messageDoc(m)}, nil
}

// update is chat.update: only the bot's own messages change. Text alone drops the blocks, blocks alone keep the text,
// and neither keeps both.
func (f *Fake) update(a args) (map[string]any, error) {
	c, err := f.channelOf(a, "channel")
	if err != nil {
		return nil, err
	}
	if !a.has("ts") {
		return nil, missing("ts")
	}
	b, err := readBody(a)
	if err != nil {
		return nil, err
	}
	i := f.indexOf(c.ID, a.str("ts"))
	switch {
	case i < 0:
		return nil, fail("message_not_found")
	case f.messages[i].BotID == "":
		return nil, fail("cant_update_message")
	}
	f.messages[i] = edited(f.messages[i], b)
	m := f.messages[i]
	f.sendChanged(m)
	return map[string]any{"channel": c.ID, "ts": m.TS, "text": m.Text, "message": map[string]any{"text": m.Text, "user": m.User}}, nil
}

func edited(m Message, b body) Message {
	switch {
	case b.markdown != "":
		m.Text, m.MarkdownText, m.Blocks = "", b.markdown, ""
	case b.blocks != "":
		m.Blocks = b.blocks
		m.Text = nonEmpty(b.text, m.Text)
	case b.text != "":
		m.Text, m.Blocks = b.text, ""
	}
	m.Edits++
	return m
}

func nonEmpty(s, or string) string {
	if s != "" {
		return s
	}
	return or
}

// postEphemeral is chat.postEphemeral: a message only user sees, kept apart because Slack never stores it.
func (f *Fake) postEphemeral(a args) (map[string]any, error) {
	c, err := f.channelOf(a, "channel")
	if err != nil {
		return nil, err
	}
	if !a.has("user") {
		return nil, missing("user")
	}
	b, err := readBody(a)
	if err != nil {
		return nil, err
	}
	if u := a.str("user"); len(c.Members) > 0 && !slices.Contains(c.Members, u) {
		return nil, fail("user_not_in_channel")
	}
	e := Ephemeral{Channel: c.ID, User: a.str("user"), TS: f.nextTS(), ThreadTS: a.str("thread_ts"), Text: b.text, MarkdownText: b.markdown, Blocks: b.blocks}
	f.ephemerals = append(f.ephemerals, e)
	return map[string]any{"message_ts": e.TS}, nil
}

// addReaction is reactions.add: the bot's reaction, kept once per name on a message.
func (f *Fake) addReaction(a args) (map[string]any, error) {
	if !a.has("name") {
		return nil, missing("name")
	}
	if !a.has("channel") || !a.has("timestamp") {
		return nil, fail("no_item_specified")
	}
	c, err := f.channelOf(a, "channel")
	if err != nil {
		return nil, err
	}
	name := strings.Trim(a.str("name"), ":")
	switch {
	case !reactionName.MatchString(name):
		return nil, fail("invalid_name")
	case !timestamp.MatchString(a.str("timestamp")):
		return nil, fail("bad_timestamp")
	case f.indexOf(c.ID, a.str("timestamp")) < 0:
		return nil, fail("message_not_found")
	}
	r := Reaction{Channel: c.ID, TS: a.str("timestamp"), Name: name, User: BotUserID}
	if slices.Contains(f.reactions, r) {
		return nil, fail("already_reacted")
	}
	f.reactions = append(f.reactions, r)
	return map[string]any{}, nil
}

// messageDoc is a message as Slack shows it in an answer or an event.
func messageDoc(m Message) map[string]any {
	doc := map[string]any{"type": "message", "user": m.User, "text": m.Text, "ts": m.TS}
	if m.BotID != "" {
		doc["bot_id"] = m.BotID
	}
	if m.ThreadTS != "" {
		doc["thread_ts"] = m.ThreadTS
	}
	if m.Blocks != "" {
		doc["blocks"] = rawJSON(m.Blocks)
	}
	if m.MarkdownText != "" {
		doc["markdown_text"] = m.MarkdownText
	}
	return doc
}
