package main

import (
	"net/http"
	"testing"
)

const connectionsDoc = `credentials:
  github:
    github_app: {app_id: 7}
rules:
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: ["POST /**"]
`

func TestTheConnectionsTabGroupsKeysIntoOneRowEachAndDrawsNoValue(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodPut, "Mia", "github/private_key", firstSecret)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodPut, "Mia", "anthropic/value", secondSecret)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings/connections"))
	page.has(t, http.StatusOK, `<h1>Settings</h1>`, `<a href="/settings/connections" aria-current>Connections</a>`,
		"Add connection", "GitHub", "Needs setup", "Tasks act as GitHub App 7", "Anthropic", "Connected", "Used for api.anthropic.com",
		"Private key", "github/private_key", "Webhook secret", "github/webhook_secret", "credentials.github.github_app.app_id", `<span class="val mono">7</span>`,
		`href="/settings"`, "Stored by Mia", ">Replace<", ">Set<", ">Missing<", `type="password"`, "Delete")
	page.lacks(t, firstSecret, secondSecret, "<h2>Keys</h2>", "Connect GitHub")
	a.do(get("Mia", "/settings/connections?open=anthropic")).has(t, http.StatusOK, `<details class="conn" open>`)
}

func TestTheConnectionsTabOffersGitHubFirstWhileNoKeyIsStored(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings/connections"))
	page.has(t, http.StatusOK, "Connect GitHub", "Needs setup", "Anthropic")
	page.lacks(t, "Add connection")
}

func TestASavedKeyDrawsItsConnectionOpenAndAnAddedKeyGetsItsOwnRow(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	set := a.do(hx(secretReq(http.MethodPut, "Mia", "github/webhook_secret", firstSecret)))
	set.has(t, http.StatusOK, `id="settings-secrets"`, `<details class="conn" open>`, "Stored by Mia")
	set.lacks(t, firstSecret)
	add := a.do(hx(req{method: http.MethodPost, path: "/api/settings/secrets", person: "Mia", form: map[string][]string{"name": {"stripe/value"}, "value": {secondSecret}}}))
	add.has(t, http.StatusOK, "stripe", "No rule in Settings uses it yet.", "stripe/value")
	add.lacks(t, secondSecret)
}
