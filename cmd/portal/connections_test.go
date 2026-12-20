package main

import (
	"net/http"
	"strings"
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

func TestTheConnectionsTableShowsTheAppThenEachKeyAndDrawsNoValue(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodPut, "Mia", "github/private_key", firstSecret)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodPut, "Mia", "anthropic/value", secondSecret)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings/connections"))
	page.has(t, http.StatusOK, `>Connections</h1>`, `href="/settings/connections" aria-current="page"><span class="os-sidebar-text">Connections</span>`,
		"GitHub and 1 key", `<span class="mo-st-warn">1 missing</span>`, `href="/settings/connections?add"`, "Add key",
		">GitHub App<", ">Keys<", "App id", `<span class="mo-mono">7</span>`, "Private key", "Webhook secret", " · GitHub events are refused without it", `data-key="github/webhook_secret"`,
		`<span class="mo-mono">anthropic</span>`, "api.anthropic.com", `aria-label="Stored, hidden"`, `title="Stored by Mia, `,
		"Replace the value…", "Delete…", `hx-delete="/api/settings/secrets/anthropic/value"`, ">Set<", "Missing", `type="password"`,
		`href="/settings/yaml"`, "Dots mean a value is stored.")
	page.lacks(t, firstSecret, secondSecret, "Connect GitHub", `id="addkey"`)
}

func TestTheAppsPrivateKeySaysWhatFailsWithoutItNotThatARuleNeedsIt(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings/connections"))
	page.has(t, http.StatusOK, `data-key="github/private_key"`, " · Tasks cannot act as the App without it")
	if row := between(t, page.body, `data-key="github/private_key"`, "</tr>"); strings.Contains(row, "a rule needs it") {
		t.Errorf("the private key's row says a rule needs it: %s", row)
	}
}

func TestAddKeyDrawsTheRowThatTakesANewKeyAtTheTopOfTheKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings/connections?add"))
	page.has(t, http.StatusOK, `id="addkey"`, `hx-post="/api/settings/secrets"`, `aria-label="Name of the key"`, `aria-label="Value of the key"`, ">Store<", ">Cancel<")
}

func TestTheSectionListCountsTheMissingValues(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	a.do(get("Mia", "/settings")).has(t, http.StatusOK, `<span id="setnote-connections" class="os-sidebar-count"><span class="mo-st-warn">3 missing</span></span>`)
	set := a.do(hx(secretReq(http.MethodPut, "Mia", "github/webhook_secret", firstSecret)))
	set.has(t, http.StatusOK, `id="settings-secrets"`, "2 missing", `id="setnote-connections"`, `id="setlead"`, `hx-swap-oob="true"`)
	set.lacks(t, firstSecret)
}

func TestAKeyAddedByItsBareNameStoresItsValueAndABadNameIsRefused(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, connectionsDoc)).has(t, http.StatusOK)
	add := a.do(hx(req{method: http.MethodPost, path: "/api/settings/secrets", person: "Mia", form: map[string][]string{"name": {"stripe"}, "value": {secondSecret}}}))
	add.has(t, http.StatusOK, `<span class="mo-mono">stripe</span>`, "No rule uses it yet", `data-key="stripe/value"`)
	add.lacks(t, secondSecret, `id="addkey"`)
	a.do(get("Mia", "/api/settings/secrets")).has(t, http.StatusOK, `"name":"stripe/value","set":true`)
	a.do(req{method: http.MethodPost, path: "/api/settings/secrets", person: "Mia", form: map[string][]string{"name": {"Stripe Key"}, "value": {secondSecret}}}).
		has(t, http.StatusBadRequest, "A key is named name/value")
}
