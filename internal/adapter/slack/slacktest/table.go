package slacktest

import (
	"slices"
	"strings"
)

// tokenKind is the kind of token a method takes: Slack's pages name the bot token for the Web API methods and the
// app-level token for apps.connections.open alone.
type tokenKind uint8

const (
	botScoped tokenKind = iota
	appLevel
)

// handler is one row of the method table: what Slack's page for the method says of the token it takes and the scopes it
// asks, and how the fake serves it. A call is held to needs before its arguments are read. needs gives the scopes of
// which the token must hold one, and none for a method that asks no scope.
type handler struct {
	// page is Slack's own page for the method, where the scopes and the token kind come from.
	page  string
	token tokenKind
	needs func(f *Fake, a args) []string
	run   func(f *Fake, a args) (map[string]any, error)
}

const methodPages = "https://docs.slack.dev/reference/methods/"

// methods is the table of every Web API method moor calls. A method moor calls that is not here is a gap, which fails
// the test that reached it. The scopes are the ones Slack's page names: "Bot token" for each, and for
// apps.connections.open the "App-level token" connections:write. The page of conversations.info lists
// channels:read, groups:read, im:read and mpim:read, and the scope's own page (docs.slack.dev/reference/scopes/<scope>)
// says which kind of conversation it covers.
func methods() map[string]handler {
	return map[string]handler{
		"auth.test":             {methodPages + "auth.test", botScoped, none, (*Fake).authTest},
		"chat.postMessage":      {methodPages + "chat.postMessage", botScoped, scopes("chat:write"), (*Fake).postMessage},
		"chat.update":           {methodPages + "chat.update", botScoped, scopes("chat:write"), (*Fake).update},
		"chat.postEphemeral":    {methodPages + "chat.postEphemeral", botScoped, scopes("chat:write"), (*Fake).postEphemeral},
		"reactions.add":         {methodPages + "reactions.add", botScoped, scopes("reactions:write"), (*Fake).addReaction},
		"users.info":            {methodPages + "users.info", botScoped, scopes("users:read"), (*Fake).userInfo},
		"conversations.info":    {methodPages + "conversations.info", botScoped, kindOfChannel, (*Fake).conversationInfo},
		"apps.connections.open": {methodPages + "apps.connections.open", appLevel, scopes("connections:write"), (*Fake).openConnection},
	}
}

func none(*Fake, args) []string { return nil }

func scopes(want ...string) func(*Fake, args) []string {
	return func(*Fake, args) []string { return want }
}

// kindOfChannel is conversations.info's scope: the one of the channel's kind when the bot finds the channel, and any of
// the four when it does not. This is stricter than the page, which lists the four with no per-kind rule, and unsourced.
func kindOfChannel(f *Fake, a args) []string {
	if c, ok := f.channels[a.str("channel")]; ok && f.botSees(c) {
		if c.Private {
			return []string{"groups:read"}
		}
		return []string{"channels:read"}
	}
	return []string{"channels:read", "groups:read", "im:read", "mpim:read"}
}

// checkScope answers missing_scope as Slack does, naming the scopes the call takes and the ones the token has. The needed
// and provided fields rest on Slack SDK issue reports, not on a page, which sources only the X-OAuth-Scopes header.
func (m handler) checkScope(f *Fake, a args, held []string) error {
	needed := m.needs(f, a)
	if len(needed) == 0 || slices.ContainsFunc(needed, func(s string) bool { return slices.Contains(held, s) }) {
		return nil
	}
	return apiError{code: "missing_scope", scoped: true, needed: strings.Join(needed, ","), provided: strings.Join(held, ",")}
}
