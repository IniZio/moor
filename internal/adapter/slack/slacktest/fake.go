// Package slacktest is a Slack that speaks the few calls moor's Slack adapter makes, over Socket Mode. It serves the
// Web API methods auth.test, chat.postMessage, chat.update, chat.postEphemeral, reactions.add, users.info,
// conversations.info and apps.connections.open, with Slack's ok and error envelope, its token and scope checks (a
// missing scope answers with the scopes needed and provided, and every answer says the token's scopes in X-OAuth-Scopes)
// and its rate-limit answer. It
// keeps what is posted, edited and reacted to, hands out the Socket Mode link, and sends envelopes down it the way Slack
// does: one connection gets each, an envelope not acknowledged is sent again, and a person's mention, message, edit or
// button press is an envelope the fake builds. It keeps a record of every call, so a test can say what the adapter did.
// A test never reaches the real Slack API.
package slacktest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// What the fake's workspace and app are called.
const (
	Team      = "T0FAKE"
	Domain    = "fake-workspace"
	AppID     = "A0FAKE"
	BotUserID = "U0BOT"
	BotID     = "B0BOT"
	// BotToken and AppToken are the only tokens the fake knows: the bot token that the Web API methods take, and the
	// app-level token that only apps.connections.open takes.
	BotToken = "xoxb-fake-" + Team
	AppToken = "xapp-fake-" + AppID
)

// DefaultScopes are the bot scopes the design's Slack app is installed with.
var DefaultScopes = []string{"app_mentions:read", "chat:write", "reactions:write", "users:read", "users:read.email", "channels:read", "groups:read"}

// User is a person in the workspace, as users.info shows them.
type User struct {
	ID, Name, RealName, DisplayName string
	// Email is shown only when the bot has the users:read.email scope; empty for a profile with none.
	Email string
	// Guest is a restricted account, and SingleChannelGuest a single-channel guest, which is restricted too.
	Guest, SingleChannelGuest bool
	// Connect is a person from another workspace in a Slack Connect channel.
	Connect bool
	// Team is the workspace the person belongs to, empty for the fake's own: one of another workspace of the same
	// organisation, where the app is installed across it, is no stranger.
	Team string
	// Deleted is a deactivated account.
	Deleted bool
	// EmailUnconfirmed is an account whose email Slack has not confirmed, and NoEmailConfirmed one whose users.info
	// leaves is_email_confirmed out.
	EmailUnconfirmed, NoEmailConfirmed bool
}

// Channel is a conversation of the workspace.
type Channel struct {
	ID, Name string
	Private  bool
	// ExtShared makes it a Slack Connect channel, shared with another workspace.
	ExtShared bool
	Archived  bool
	// Members names who is in it; empty lets every user in. A private channel whose members leave the bot out is not
	// found by the bot.
	Members []string
}

// Message is a message the fake keeps: one the bot posted, or one a person sent.
type Message struct {
	Channel  string `json:"channel"`
	TS       string `json:"ts"`
	ThreadTS string `json:"thread_ts,omitempty"`
	// User is the author, the bot's user id for the bot, and BotID is set only for the bot's.
	User  string `json:"user"`
	BotID string `json:"bot_id,omitempty"`
	Text  string `json:"text"`
	// MarkdownText is the markdown_text a post carried, which Slack keeps apart from text.
	MarkdownText string `json:"markdown_text,omitempty"`
	// Blocks is the Block Kit JSON array, empty for none.
	Blocks string `json:"blocks,omitempty"`
	// Edits counts the times chat.update or a person's edit changed it.
	Edits int `json:"edits"`
}

// Reaction is an emoji a user put on a message, kept once per user and name.
type Reaction struct {
	Channel string `json:"channel"`
	TS      string `json:"ts"`
	Name    string `json:"name"`
	User    string `json:"user"`
}

// Ephemeral is a message only one user sees. Slack never stores one, so the fake keeps it apart from the messages.
type Ephemeral struct {
	Channel      string `json:"channel"`
	User         string `json:"user"`
	TS           string `json:"ts"`
	ThreadTS     string `json:"thread_ts,omitempty"`
	Text         string `json:"text"`
	MarkdownText string `json:"markdown_text,omitempty"`
	Blocks       string `json:"blocks,omitempty"`
}

// Call is one Web API request the fake served, as the adapter made it.
type Call struct {
	// Method is the Slack method name, such as chat.postMessage.
	Method string `json:"method"`
	// Token is the token the request carried, empty for none.
	Token string `json:"token"`
	// Args are the arguments the request carried, from its JSON or form body and query, without the token.
	Args map[string]any `json:"args"`
	// OK is the answer's ok, Error its error code, and Status its HTTP status.
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Status int    `json:"status"`
}

// Str reads the argument name as text, empty when it was not sent or is not text.
func (c Call) Str(name string) string {
	s, _ := c.Args[name].(string)
	return s
}

// Fake is the fake Slack. Make it with New, and give the adapter API().
type Fake struct {
	srv *httptest.Server
	// t is the test the fake serves, nil for a fake run by hand; a call to a method the table lacks fails it.
	t testing.TB

	mu         sync.Mutex
	scopes     []string
	appScopes  []string
	users      map[string]User
	channels   map[string]Channel
	messages   []Message
	reactions  []Reaction
	ephemerals []Ephemeral
	calls      []Call
	fails      map[string][]Failure
	holds      map[string][]chan struct{}
	revoked    map[string]bool
	clock      int
	sock       sockets
	// site is the address auth.test gives.
	site string
}

// Option is a way the fake's app is made: with the scopes it was installed with.
type Option func(*Fake)

// WithScopes creates the app with the bot scopes given, instead of DefaultScopes.
func WithScopes(scopes ...string) Option { return func(f *Fake) { f.scopes = slices.Clone(scopes) } }

// WithAppScopes creates the app with the app-level token's scopes given, instead of connections:write.
func WithAppScopes(scopes ...string) Option {
	return func(f *Fake) { f.appScopes = slices.Clone(scopes) }
}

// New starts the fake. Close stops it.
func New(opts ...Option) *Fake {
	f := &Fake{
		scopes:    slices.Clone(DefaultScopes),
		appScopes: []string{"connections:write"},
		users:     map[string]User{BotUserID: {ID: BotUserID, Name: "moor", RealName: "moor"}},
		channels:  map[string]Channel{},
		fails:     map[string][]Failure{},
		holds:     map[string][]chan struct{}{},
		revoked:   map[string]bool{},
		sock:      newSockets(),
		site:      "https://" + Domain + ".slack.com/",
	}
	for _, o := range opts {
		o(f)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/", f.serveAPI)
	mux.HandleFunc("/link/", f.serveLink)
	mux.HandleFunc("/_fake/", f.serveAdmin)
	f.srv = httptest.NewServer(mux)
	return f
}

// NewForTest starts the fake and stops it when the test ends. A call to a Web API method the fake's table has no row
// for fails the test.
func NewForTest(t testing.TB, opts ...Option) *Fake {
	t.Helper()
	f := New(append(opts, func(f *Fake) { f.t = t })...)
	t.Cleanup(f.Close)
	return f
}

// Close drops every Socket Mode connection and stops the fake.
func (f *Fake) Close() {
	f.closeSockets()
	f.srv.Close()
}

// URL is the fake's address, without a path.
func (f *Fake) URL() string { return f.srv.URL }

// API is the Web API's base address, ending in a slash as the adapter's API setting does.
func (f *Fake) API() string { return f.srv.URL + "/api/" }

// SetScopes sets the scopes the bot token has, which every method and event is held to.
func (f *Fake) SetScopes(scopes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scopes = slices.Clone(scopes)
}

// SetAppScopes sets the scopes the app-level token has; apps.connections.open needs connections:write.
func (f *Fake) SetAppScopes(scopes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appScopes = slices.Clone(scopes)
}

// AddUser adds a person to the workspace, or changes the one with that id. A name and real name left empty are the id.
func (f *Fake) AddUser(u User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u.Name == "" {
		u.Name = strings.ToLower(u.ID)
	}
	if u.RealName == "" {
		u.RealName = u.Name
	}
	if u.DisplayName == "" {
		u.DisplayName = u.Name
	}
	f.users[u.ID] = u
}

// AddChannel adds a channel to the workspace, or changes the one with that id.
func (f *Fake) AddChannel(c Channel) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Name == "" {
		c.Name = strings.ToLower(c.ID)
	}
	f.channels[c.ID] = c
}

// Revoke makes the token answer token_revoked from now on, as one of an app taken out of the workspace does.
func (f *Fake) Revoke(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked[token] = true
}

// Calls lists the Web API requests served, oldest first.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// CallsTo lists the requests to the method, oldest first.
func (f *Fake) CallsTo(method string) []Call {
	return slices.DeleteFunc(f.Calls(), func(c Call) bool { return c.Method != method })
}

// Count tells how many requests the method had, those that failed too.
func (f *Fake) Count(method string) int { return len(f.CallsTo(method)) }

// Messages lists every message kept, oldest first: the bot's posts and the people's.
func (f *Fake) Messages() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.messages)
}

// Message finds the message at ts in channel.
func (f *Fake) Message(channel, ts string) (Message, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.indexOf(channel, ts); i >= 0 {
		return f.messages[i], true
	}
	return Message{}, false
}

// Reactions lists the reactions kept, oldest first.
func (f *Fake) Reactions() []Reaction {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reactions)
}

// Ephemerals lists the ephemeral messages posted, oldest first.
func (f *Fake) Ephemerals() []Ephemeral {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ephemerals)
}

func (f *Fake) indexOf(channel, ts string) int {
	return slices.IndexFunc(f.messages, func(m Message) bool { return m.Channel == channel && m.TS == ts })
}

func (f *Fake) hasScope(held []string, scope string) bool { return slices.Contains(held, scope) }

// nextTS makes a message timestamp: seconds, a dot and six digits, one millisecond after the last.
func (f *Fake) nextTS() string {
	f.clock++
	micros := 1_800_000_000_000_000 + int64(f.clock)*1000
	return fmt.Sprintf("%d.%06d", micros/1_000_000, micros%1_000_000)
}

// now is the time of the fake's clock in seconds, which is the time of the newest message.
func (f *Fake) now() int64 { return 1_800_000_000 + int64(f.clock)/1000 }
