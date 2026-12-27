package slacktest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// scopeCase is a call that a token without the scope the method needs makes. drop is the scope the app is created
// without, and needed what Slack's answer names.
type scopeCase struct {
	name, method, token string
	drop, needed        string
	channel             string
}

var scopeCases = []scopeCase{
	{"a post", "chat.postMessage", BotToken, "chat:write", "chat:write", shop},
	{"an edit", "chat.update", BotToken, "chat:write", "chat:write", shop},
	{"an ephemeral", "chat.postEphemeral", BotToken, "chat:write", "chat:write", shop},
	{"a reaction", "reactions.add", BotToken, "reactions:write", "reactions:write", shop},
	{"a user lookup", "users.info", BotToken, "users:read", "users:read", shop},
	{"a public channel lookup", "conversations.info", BotToken, "channels:read", "channels:read", shop},
	{"a private channel lookup", "conversations.info", BotToken, "groups:read", "groups:read", "G0PRIV"},
	{"the link", "apps.connections.open", AppToken, "connections:write", "connections:write", shop},
}

// without is the bot scopes the design's app has, less the scope.
func without(scope string) []string {
	return slices.DeleteFunc(slices.Clone(DefaultScopes), func(s string) bool { return s == scope })
}

func scopeFake(t *testing.T, c scopeCase) *Fake {
	t.Helper()
	opts := []Option{WithScopes(without(c.drop)...)}
	if c.token == AppToken {
		opts = []Option{WithAppScopes()}
	}
	f := NewForTest(t, opts...)
	f.AddChannel(Channel{ID: shop, Name: "shop"})
	f.AddChannel(Channel{ID: "G0PRIV", Name: "secret", Private: true})
	f.AddUser(User{ID: kai, Name: "kai"})
	return f
}

func callArgs(channel string) map[string]any {
	return map[string]any{"channel": channel, "text": "x", "user": kai, "name": "eyes", "timestamp": "1.1", "ts": "1.1"}
}

func TestAMissingScopeAnswersAsSlackDoesWithNeededProvidedAndTheHeader(t *testing.T) {
	t.Parallel()
	for _, c := range scopeCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantMissingScope(t, c)
		})
	}
}

func wantMissingScope(t *testing.T, c scopeCase) {
	t.Helper()
	f := scopeFake(t, c)
	provided := strings.Join(f.heldBy(methods()[c.method]), ",")
	status, header, doc := api(t, f, c.method, c.token, callArgs(c.channel))
	if status != http.StatusOK || doc["ok"] != false || doc["error"] != "missing_scope" {
		t.Fatalf("%s without %s: status %d, answer %v, want ok false and missing_scope", c.method, c.drop, status, doc)
	}
	if doc["needed"] != c.needed || doc["provided"] != provided {
		t.Errorf("answer %v, want needed %q and provided %q", doc, c.needed, provided)
	}
	if got := header.Get("X-OAuth-Scopes"); got != provided {
		t.Errorf("X-OAuth-Scopes %q, want the token's scopes %q", got, provided)
	}
}

func TestACallWithTheScopeIsNotRefusedAndStillSaysTheTokensScopes(t *testing.T) {
	t.Parallel()
	for _, c := range scopeCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := NewForTest(t)
			f.AddChannel(Channel{ID: shop, Name: "shop"})
			f.AddChannel(Channel{ID: "G0PRIV", Name: "secret", Private: true})
			f.AddUser(User{ID: kai, Name: "kai"})
			_, header, doc := api(t, f, c.method, c.token, callArgs(c.channel))
			if doc["error"] == "missing_scope" {
				t.Errorf("%s with the full scope set: answer %v", c.method, doc)
			}
			want := strings.Join(DefaultScopes, ",")
			if c.token == AppToken {
				want = "connections:write"
			}
			if got := header.Get("X-OAuth-Scopes"); got != want {
				t.Errorf("X-OAuth-Scopes %q, want %q", got, want)
			}
		})
	}
}

func TestAChannelTheBotCannotFindNeedsAnyOfTheFourReadScopes(t *testing.T) {
	t.Parallel()
	f := NewForTest(t, WithScopes("chat:write"))
	_, _, doc := api(t, f, "conversations.info", BotToken, map[string]any{"channel": "C0NONE"})
	if doc["error"] != "missing_scope" || doc["needed"] != "channels:read,groups:read,im:read,mpim:read" {
		t.Errorf("answer %v, want missing_scope that names the four read scopes", doc)
	}
	if got := errorOf(t, NewForTest(t, WithScopes("im:read")), "conversations.info", map[string]any{"channel": "C0NONE"}); got != "channel_not_found" {
		t.Errorf("a token with im:read: error %q, want channel_not_found, as any one of the four passes", got)
	}
}

func TestAMethodWithNoScopeTakesAnAppWithNone(t *testing.T) {
	t.Parallel()
	f := NewForTest(t, WithScopes())
	if _, _, doc := api(t, f, "auth.test", BotToken, map[string]any{}); doc["ok"] != true {
		t.Errorf("auth.test with no scopes: answer %v, want ok, as its page asks none", doc)
	}
}

func TestEveryRowOfTheTableHasItsPageAndItsScopeTest(t *testing.T) {
	t.Parallel()
	tested := map[string]bool{"auth.test": true}
	for _, c := range scopeCases {
		tested[c.method] = true
	}
	for name, m := range methods() {
		if m.page != methodPages+name {
			t.Errorf("%s: page %q, want Slack's page %s%s", name, m.page, methodPages, name)
		}
		if !tested[name] {
			t.Errorf("%s has a row but no scope case in scopeCases", name)
		}
	}
}

// spy is the test a fake serves when a test checks what the fake does to its test.
type spy struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (s *spy) Error(args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs = append(s.errs, fmt.Sprint(args...))
}

func TestAMethodNotInTheTableFailsTheTestAndAnswersUnknownMethod(t *testing.T) {
	t.Parallel()
	s := &spy{TB: t}
	f := NewForTest(s)
	status, _, doc := api(t, f, "chat.nothing", BotToken, map[string]any{"channel": shop, "text": "x"})
	if status != http.StatusOK || doc["error"] != "unknown_method" {
		t.Errorf("answer %d %v, want unknown_method, as Slack answers a method it has not got", status, doc)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.errs) != 1 || !strings.Contains(s.errs[0], "chat.nothing") || !strings.Contains(s.errs[0], "no row in the fake's method table") {
		t.Errorf("the test was failed with %q, want one failure that names chat.nothing", s.errs)
	}
}

func TestANewFakeIsMadeWithTheScopesGiven(t *testing.T) {
	t.Parallel()
	f := NewForTest(t, WithScopes("users:read"), WithAppScopes("connections:write", "authorizations:read"))
	f.AddUser(User{ID: kai, Name: "kai"})
	_, header, doc := api(t, f, "users.info", BotToken, map[string]any{"user": kai})
	if doc["ok"] != true || header.Get("X-OAuth-Scopes") != "users:read" {
		t.Errorf("users.info: answer %v, header %q, want ok and users:read", doc, header.Get("X-OAuth-Scopes"))
	}
	_, header, _ = api(t, f, "apps.connections.open", AppToken, map[string]any{})
	if got := header.Get("X-OAuth-Scopes"); got != "connections:write,authorizations:read" {
		t.Errorf("app-level scopes %q, want the two given", got)
	}
}
