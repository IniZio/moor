package slacktest

import "fmt"

// Sent is what sending an event did: the envelope it went in, and the timestamp of the message it is about. The
// envelope is empty when Slack would not have sent the event, because the app lacks the scope that delivers it.
type Sent struct {
	EnvelopeID string `json:"envelope_id"`
	EventID    string `json:"event_id"`
	TS         string `json:"ts"`
}

// Mention is a person writing to the bot in a channel or thread: the words after the mention, which the fake puts first.
type Mention struct {
	Channel string `json:"channel"`
	User    string `json:"user"`
	Text    string `json:"text"`
	// ThreadTS makes it a reply in that thread.
	ThreadTS string `json:"thread_ts"`
	// EventID makes it the event with that id: a second send of the same id is a duplicate of the first, in a new
	// envelope, and stores no new message.
	EventID string `json:"event_id"`
}

// UserMessage is a person's message with no mention, for a message event.
type UserMessage struct {
	Channel  string `json:"channel"`
	User     string `json:"user"`
	Text     string `json:"text"`
	ThreadTS string `json:"thread_ts"`
}

// Press is a person pressing a button of a message the bot posted.
type Press struct {
	User      string `json:"user"`
	Channel   string `json:"channel"`
	MessageTS string `json:"message_ts"`
	ActionID  string `json:"action_id"`
	BlockID   string `json:"block_id"`
	Value     string `json:"value"`
}

// SendMention has a person mention the bot: the fake keeps the message, so a reaction or a reply finds it, and sends
// an app_mention event. Slack sends it only to an app with the app_mentions:read scope.
func (f *Fake) SendMention(m Mention) (Sent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if dup, ok := f.sock.events[m.EventID]; ok && m.EventID != "" {
		ev, _ := dup["event"].(map[string]any)
		ts, _ := ev["ts"].(string)
		return Sent{EnvelopeID: f.enqueue("events_api", dup), EventID: m.EventID, TS: ts}, nil
	}
	msg, err := f.keep(m.Channel, m.User, "<@"+BotUserID+"> "+m.Text, m.ThreadTS)
	if err != nil {
		return Sent{}, err
	}
	ev := map[string]any{"type": "app_mention", "user": m.User, "text": msg.Text, "ts": msg.TS, "channel": m.Channel, "event_ts": msg.TS}
	setThread(ev, m.ThreadTS)
	if !f.hasScope(f.scopes, "app_mentions:read") {
		return Sent{TS: msg.TS}, nil
	}
	return f.sendEvent(ev, m.EventID, msg.TS), nil
}

// SendMessage has a person write a message with no mention. Slack sends a message event only to an app with the
// channel's history scope: channels:history for a public channel, groups:history for a private one.
func (f *Fake) SendMessage(m UserMessage) (Sent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	msg, err := f.keep(m.Channel, m.User, m.Text, m.ThreadTS)
	if err != nil {
		return Sent{}, err
	}
	return f.sendMessageEvent(msg), nil
}

// SendEdit has a person change the text of their message, and sends the message_changed event Slack sends for it.
func (f *Fake) SendEdit(channel, ts, text string) (Sent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.indexOf(channel, ts)
	if i < 0 {
		return Sent{}, fmt.Errorf("no message %s in %s", ts, channel)
	}
	f.messages[i].Text = text
	f.messages[i].Edits++
	return f.sendChanged(f.messages[i]), nil
}

// PressButton has a person press a button of a message: the interactive envelope holds a block_actions payload.
func (f *Fake) PressButton(p Press) (Sent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.indexOf(p.Channel, p.MessageTS)
	if i < 0 {
		return Sent{}, fmt.Errorf("no message %s in %s", p.MessageTS, p.Channel)
	}
	u, ok := f.users[p.User]
	if !ok {
		return Sent{}, fmt.Errorf("no user %s", p.User)
	}
	f.sock.seq++
	at := f.nextTS()
	payload := map[string]any{
		"type": "block_actions", "team": map[string]any{"id": Team, "domain": Domain}, "api_app_id": AppID, "token": "fake-verification",
		"user":       map[string]any{"id": u.ID, "username": u.Name, "team_id": u.team()},
		"container":  map[string]any{"type": "message", "message_ts": p.MessageTS, "channel_id": p.Channel, "is_ephemeral": false},
		"trigger_id": fmt.Sprintf("%d.%d.fake", f.sock.seq, f.clock), "channel": map[string]any{"id": p.Channel, "name": f.channels[p.Channel].Name},
		"message": messageDoc(f.messages[i]), "response_url": f.srv.URL + "/_fake/response",
		"actions": []any{map[string]any{"action_id": p.ActionID, "block_id": p.BlockID, "value": p.Value, "type": "button", "action_ts": at}},
	}
	return Sent{EnvelopeID: f.enqueue("interactive", payload), TS: at}, nil
}

// keep stores a person's message, which must be in a channel the fake has and from a user it has.
func (f *Fake) keep(channel, user, text, thread string) (Message, error) {
	if _, ok := f.channels[channel]; !ok {
		return Message{}, fmt.Errorf("no channel %s", channel)
	}
	if _, ok := f.users[user]; !ok {
		return Message{}, fmt.Errorf("no user %s", user)
	}
	m := Message{Channel: channel, TS: f.nextTS(), ThreadTS: thread, User: user, Text: text}
	f.messages = append(f.messages, m)
	return m, nil
}

func setThread(ev map[string]any, thread string) {
	if thread != "" {
		ev["thread_ts"] = thread
	}
}

// historyScope is the scope that delivers the message events of the channel.
func historyScope(c Channel) string {
	if c.Private {
		return "groups:history"
	}
	return "channels:history"
}

func (f *Fake) sendMessageEvent(m Message) Sent {
	c := f.channels[m.Channel]
	if !f.hasScope(f.scopes, historyScope(c)) {
		return Sent{TS: m.TS}
	}
	ev := messageDoc(m)
	ev["channel"], ev["event_ts"], ev["channel_type"] = m.Channel, m.TS, "channel"
	if c.Private {
		ev["channel_type"] = "group"
	}
	return f.sendEvent(ev, "", m.TS)
}

func (f *Fake) sendChanged(m Message) Sent {
	if !f.hasScope(f.scopes, historyScope(f.channels[m.Channel])) {
		return Sent{TS: m.TS}
	}
	at := f.nextTS()
	changed := messageDoc(m)
	changed["edited"] = map[string]any{"user": m.User, "ts": at}
	ev := map[string]any{"type": "message", "subtype": "message_changed", "hidden": true, "channel": m.Channel, "ts": at, "event_ts": at, "message": changed}
	return f.sendEvent(ev, "", m.TS)
}

// sendEvent wraps the event in the Events API's event_callback and sends it, with the mutex held.
func (f *Fake) sendEvent(ev map[string]any, eventID, ts string) Sent {
	if eventID == "" {
		f.sock.seq++
		eventID = fmt.Sprintf("Ev%08d", f.sock.seq)
	}
	payload := map[string]any{
		"token": "fake-verification", "team_id": Team, "api_app_id": AppID, "event": ev, "type": "event_callback", "event_id": eventID, "event_time": f.now(),
		"authorizations": []any{map[string]any{"team_id": Team, "user_id": BotUserID, "is_bot": true, "is_enterprise_install": false}},
	}
	f.sock.events[eventID] = payload
	return Sent{EnvelopeID: f.enqueue("events_api", payload), EventID: eventID, TS: ts}
}
