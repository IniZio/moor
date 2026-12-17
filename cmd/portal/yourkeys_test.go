package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

const yourKeysDoc = `rules:
  anthropic:
    hosts: [api.anthropic.com]
    credential: anthropic
    inject: {header: x-api-key, form: "{secret}"}
    allow: ["POST /**"]
  cursor:
    hosts: [api2.cursor.sh]
    credential: cursor
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["POST /**"]
  stripe:
    hosts: [api.stripe.com]
    credential: stripe
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**"]
`

type ownKey struct {
	Connection string   `json:"connection"`
	Hosts      []string `json:"hosts"`
	Harnesses  []string `json:"harnesses"`
	Stored     bool     `json:"stored"`
	UpdatedAt  string   `json:"updated_at"`
}

func (a *app) ownKeys(person string) map[string]ownKey {
	a.t.Helper()
	r := a.do(get(person, "/api/me/keys"))
	var list []ownKey
	if err := json.Unmarshal([]byte(r.body), &list); err != nil || r.code != http.StatusOK {
		a.t.Fatalf("keys of %s: %d %q %v", person, r.code, r.body, err)
	}
	out := map[string]ownKey{}
	for _, k := range list {
		out[k.Connection] = k
	}
	return out
}

func ownKeyReq(method, person, connection, value string) req {
	r := req{method: method, path: "/api/me/keys/" + connection, person: person}
	if value != "" {
		r.json, r.body = true, `{"value":"`+value+`"}`
	}
	return r
}

func TestYourKeysListsEachAgentKeyWithItsHarnessAndNeverAValue(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("mia@example.com", 0, yourKeysDoc)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "anthropic", firstSecret)).has(t, http.StatusOK)
	list := a.do(get("mia@example.com", "/api/me/keys"))
	list.lacks(t, firstSecret, "stripe")
	keys := a.ownKeys("mia@example.com")
	if len(keys) != 2 {
		t.Fatalf("keys %+v, want anthropic and cursor", keys)
	}
	if k := keys["anthropic"]; !k.Stored || k.UpdatedAt == "" || k.Hosts[0] != "api.anthropic.com" || k.Harnesses[0] != "claude" {
		t.Errorf("anthropic %+v", k)
	}
	if k := keys["cursor"]; k.Stored || k.Harnesses[0] != "grok" || k.Hosts[0] != "api2.cursor.sh" {
		t.Errorf("cursor %+v", k)
	}
}

func TestAnotherPersonGetsNothingOfMyKeys(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("mia@example.com", 0, yourKeysDoc)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "anthropic", firstSecret)).has(t, http.StatusOK)
	for _, k := range a.ownKeys("ken@example.com") {
		if k.Stored {
			t.Errorf("ken sees %s stored", k.Connection)
		}
	}
	page := a.do(get("ken@example.com", "/settings/keys"))
	page.has(t, http.StatusOK, "2 missing")
	page.lacks(t, firstSecret, "Replace the value")
	a.do(ownKeyReq(http.MethodDelete, "ken@example.com", "anthropic", "")).has(t, http.StatusNotFound)
	if !a.ownKeys("mia@example.com")["anthropic"].Stored {
		t.Error("ken's delete took mia's key")
	}
	for _, path := range []string{"/api/settings/secrets", "/settings/connections"} {
		a.do(get("ken@example.com", path)).lacks(t, firstSecret, "mia@example.com")
	}
}

func TestOnlyAnAgentKeyCanBeYourOwn(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("mia@example.com", 0, yourKeysDoc)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "stripe", firstSecret)).
		has(t, http.StatusBadRequest, "stripe is not an agent key. Only a key a model rule of the organisation settings names can be your own.")
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "cursor", "")).has(t, http.StatusBadRequest, "Type the value to store.")
}

func TestRemovingYourKeyMakesItMissingAgain(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("mia@example.com", 0, yourKeysDoc)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "cursor", firstSecret)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodDelete, "mia@example.com", "cursor", "")).has(t, http.StatusOK)
	if a.ownKeys("mia@example.com")["cursor"].Stored {
		t.Error("cursor is still stored after its removal")
	}
	a.do(ownKeyReq(http.MethodDelete, "mia@example.com", "cursor", "")).has(t, http.StatusNotFound)
}

func TestTheYourKeysPageDrawsEachRowAsTheBenchDoes(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("mia@example.com", 0, yourKeysDoc)).has(t, http.StatusOK)
	a.do(ownKeyReq(http.MethodPut, "mia@example.com", "anthropic", firstSecret)).has(t, http.StatusOK)
	page := a.do(get("mia@example.com", "/settings/keys"))
	page.has(t, http.StatusOK, `>Your keys</h1>`, "2 agent keys", `<span class="mo-st-warn">1 missing</span>`,
		">Your key<", ">Used for<", ">Value<", ">Stored<", `<span class="mo-mono">anthropic</span>`, "claude · api.anthropic.com",
		"grok · api2.cursor.sh", `aria-label="Stored, hidden"`, " · a grok task you start is refused", `aria-label="Set your cursor key"`,
		"Replace the value…", "Remove…", `hx-delete="/api/me/keys/anthropic"`, `href="/settings/keys?set=cursor"`,
		"Only you see your keys; nobody else can tell whether you have one.")
	page.lacks(t, firstSecret, "stripe", `id="ownkey"`)
	open := a.do(get("mia@example.com", "/settings/keys?set=cursor"))
	open.has(t, http.StatusOK, `class="mo-sv-row mo-st-new" data-key="cursor"`, `hx-put="/api/me/keys/cursor"`, `aria-label="Value of your cursor key"`,
		"Not shown again once stored.", ">Store<", ">Cancel<")
	open.lacks(t, firstSecret)
	a.do(get("mia@example.com", "/settings/connections")).has(t, http.StatusOK, `<a class="mo-st-gh-act mo-st-link" href="/settings/keys">Your keys</a>`)
	set := a.do(hx(req{method: http.MethodPut, path: "/api/me/keys/cursor", person: "mia@example.com", form: url.Values{"value": {secondSecret}}}))
	set.has(t, http.StatusOK, `id="your-keys"`, "2 agent keys", `id="setlead"`, `hx-swap-oob="true"`)
	set.lacks(t, secondSecret, "missing")
}

func TestAServiceTokenCannotStoreKeys(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	for _, q := range []req{
		asService(http.MethodGet, "/api/me/keys", tok, ""),
		asService(http.MethodPut, "/api/me/keys/anthropic", tok, `{"value":"`+secondSecret+`"}`),
		asService(http.MethodDelete, "/api/me/keys/anthropic", tok, ""),
		asService(http.MethodGet, "/settings/keys", tok, ""),
	} {
		r.do(q).has(t, http.StatusForbidden, "A service token cannot store keys. Sign in as yourself.")
	}
}
