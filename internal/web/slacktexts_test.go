package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const (
	slackNotConnected = "Slack is not connected: Slack refused the app-level token: the token is not valid"
	slackAppUseText   = "Lets moor hear mentions in Slack"
)

// slackKeys is the organisation's keys as Connections reads them, with the slack-app secret stored or not.
type slackKeys struct {
	SettingsService
	stored bool
}

func (slackKeys) Current(context.Context) (domain.SettingsVersion, error) {
	return domain.SettingsVersion{}, nil
}

func (slackKeys) Newest(context.Context) (domain.Settings, error) { return domain.Settings{}, nil }

func (s slackKeys) Secrets(context.Context) ([]domain.SecretChip, error) {
	if !s.stored {
		return nil, nil
	}
	return []domain.SecretChip{{Name: "slack-app/value", SetBy: "Mia", SetAt: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}}, nil
}

func (slackKeys) YourKeys(context.Context, domain.Person) ([]domain.OwnKey, error) { return nil, nil }

// keptLink is the state of the link to a chat surface the portal kept, if any.
type keptLink struct {
	reason string
	kept   bool
}

func (k keptLink) SurfaceLink(_ context.Context, surface string) (string, bool, error) {
	if surface != "slack" {
		return "", false, nil
	}
	return k.reason, k.kept, nil
}

func connectionsOf(t *testing.T, stored bool, links SurfaceLinks) string {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{Settings: slackKeys{stored: stored}, Links: links})
	if err != nil {
		t.Fatal(err)
	}
	w := get(h, "/settings/connections", "", "Mia")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %.300s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

func hasNone(t *testing.T, what, body string, nots ...string) {
	t.Helper()
	for _, not := range nots {
		if strings.Contains(body, not) {
			t.Errorf("%s: body holds %q", what, not)
		}
	}
}

// The slack-app secret is a line that says what it is in a person's words, and its value is never drawn.
func TestTheSlackAppSecretIsALineThatSaysWhatItIsAndShowsNoValue(t *testing.T) {
	body := connectionsOf(t, true, keptLink{kept: true})
	wantIn(t, "stored and connected", body, `data-key="slack-app/value"`, `<span class="mo-mono">slack-app</span>`, slackAppUseText, `aria-label="Stored, hidden"`, `type="password"`)
	hasNone(t, "stored and connected", body, "Slack is not connected", "No rule uses it yet")
}

// A socket Slack refused says so, with the reason the portal kept, and the row still takes a new value.
func TestSettingsSaysSlackIsNotConnectedWithTheReasonKept(t *testing.T) {
	body := connectionsOf(t, true, keptLink{reason: slackNotConnected, kept: true})
	wantIn(t, "refused", body, `<span class="mo-st-warn">`+slackNotConnected+`</span>`, `data-key="slack-app/value"`, "Replace the value…")
	hasNone(t, "refused", body, "Slack is connected", "Slack is connecting")
}

// Once a replica holds an open socket the portal keeps no reason, and the page says the link is open, not warning.
func TestSettingsSaysSlackIsConnectedOnceASocketIsOpen(t *testing.T) {
	body := connectionsOf(t, true, keptLink{reason: "", kept: true})
	wantIn(t, "connected", body, `data-note-for="slack-app/value"`, `<span class="mo-sv-muted">Slack is connected.</span>`)
	hasNone(t, "connected", body, "Slack is not connected", "Slack is connecting", `<span class="mo-st-warn">Slack is connected.`)
}

// A secret never set with a reason kept shows the row that takes the value and no warning: the portal keeps that reason
// on every install, so an organisation that never asked for Slack must not read it. The top bar does not count the row
// among the missing keys either.
func TestSettingsShowsTheSlackRowButNoSentenceWhenTheSecretWasNeverSet(t *testing.T) {
	const reason = "Slack is not connected: there is no app-level token"
	before := missingKeys(t, connectionsOf(t, true, nil))
	body := connectionsOf(t, false, keptLink{reason: reason, kept: true})
	wantIn(t, "never set", body, `data-key="slack-app/value"`, slackAppUseText, "Not set")
	hasNone(t, "never set", body, reason, "Slack is not connected", `data-note-for`)
	if after := missingKeys(t, body); after != before {
		t.Errorf("the top bar counts %s missing keys with the Slack row unset, %s with it set", after, before)
	}
	if got, want := keysLead(t, body), "GitHub and 0 keys"; got != want {
		t.Errorf("the top bar says %q with the Slack row unset, want %q: a key nobody set up is not a key listed", got, want)
	}
}

// A secret just saved is read by each replica within seconds: until one opens its socket the row says Slack is
// connecting, whether the portal kept nothing yet or the last thing kept was that the secret held no token.
func TestSettingsSaysSlackIsConnectingWhileNoReplicaHoldsASocket(t *testing.T) {
	for name, links := range map[string]SurfaceLinks{
		"none kept":     keptLink{},
		"no token kept": keptLink{reason: domain.SlackNotConnected + domain.SlackNoToken, kept: true},
	} {
		body := connectionsOf(t, true, links)
		wantIn(t, name, body, `data-key="slack-app/value"`, `aria-label="Stored, hidden"`, `data-note-for="slack-app/value"`, `<span class="mo-sv-muted">Slack is connecting.</span>`)
		hasNone(t, name, body, "Slack is not connected", "Slack is connected", "there is no app-level token")
	}
}

// With no link state to read the page cannot tell, and draws no sentence.
func TestSettingsSaysNothingOfSlackWhenTheSecretIsSetAndTheLinkCannotBeRead(t *testing.T) {
	body := connectionsOf(t, true, nil)
	wantIn(t, "no link state", body, `data-key="slack-app/value"`, `aria-label="Stored, hidden"`)
	hasNone(t, "no link state", body, "Slack is", `data-note-for`)
}

// The slack-app row is always listed, as the one place a person learns Slack can be turned on. While the secret was
// never set it reads "Not set", draws no sentence, and is no missing key and no counted key in the top bar.
func TestSettingsListsTheSlackRowWhileTheSecretWasNeverSetAndNoReasonIsKept(t *testing.T) {
	for name, links := range map[string]SurfaceLinks{"no link state": nil, "none kept": keptLink{}, "kept empty": keptLink{kept: true}} {
		body := connectionsOf(t, false, links)
		wantIn(t, name, body, `data-key="slack-app/value"`, slackAppUseText, "Not set")
		hasNone(t, name, body, "Slack is not connected", `data-note-for`)
		if got, want := missingKeys(t, body), missingKeys(t, connectionsOf(t, true, nil)); got != want {
			t.Errorf("%s: the top bar counts %s missing keys with the Slack row unset, %s with it set", name, got, want)
		}
		if got, want := keysLead(t, body), "GitHub and 0 keys"; got != want {
			t.Errorf("%s: the top bar says %q, want %q", name, got, want)
		}
	}
}

// missingKeys is the count the top bar of Connections gives for the keys that have no value yet.
func missingKeys(t *testing.T, body string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)id="setlead".*?(\d+) missing`).FindStringSubmatch(body)
	if m == nil {
		return "none"
	}
	return m[1]
}

// keysLead is how many keys the top bar of Connections says there are.
func keysLead(t *testing.T, body string) string {
	t.Helper()
	m := regexp.MustCompile(`id="setlead"[^>]*>\s*(GitHub and \d+ keys?)`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no count of keys in the top bar")
	}
	return m[1]
}
