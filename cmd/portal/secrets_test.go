package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// Synthetic values, never real ones.
const (
	firstSecret  = "synthetic-first-5c2a"
	secondSecret = "synthetic-second-8e4b"
)

const secretsDoc = `credentials:
  staging:
    value: not set
rules:
  staging:
    hosts: [api.example.com]
    credential: staging
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**"]
`

func secretsApp(t *testing.T) (*app, tokens) {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" })
	a.do(put("Mia", 0, secretsDoc)).has(t, http.StatusOK)
	a.seed(seeded("41", 1, domain.Running, "Mia"))
	return a, newTokens(a.key)
}

func secretReq(method, person, name, value string) req {
	r := req{method: method, path: "/api/settings/secrets/" + name, person: person}
	if value != "" {
		r.form = url.Values{"value": {value}}
	}
	return r
}

type listedSecret struct {
	Name  string    `json:"name"`
	Scope string    `json:"scope"`
	Set   bool      `json:"set"`
	SetBy string    `json:"set_by"`
	SetAt time.Time `json:"set_at"`
}

func (a *app) secrets(person string) []listedSecret {
	a.t.Helper()
	r := a.do(get(person, "/api/settings/secrets"))
	var out []listedSecret
	if err := json.Unmarshal([]byte(r.body), &out); err != nil || r.code != http.StatusOK {
		a.t.Fatalf("secrets: %d %q %v", r.code, r.body, err)
	}
	return out
}

func (a *app) stagingValue(tk tokens) reply {
	return a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), `{"task":"41","credential":"staging"}`))
}

func TestASecretSetThroughTheAPIIsListedWithoutItsValueAndReachesTheProxy(t *testing.T) {
	t.Parallel()
	a, tk := secretsApp(t)
	set := a.do(secretReq(http.MethodPut, "Mia", "staging/value", firstSecret))
	set.has(t, http.StatusOK)
	set.lacks(t, firstSecret)
	got := a.secrets("Ken")
	if len(got) != 1 || got[0].Name != "staging/value" || got[0].Scope != "org" || !got[0].Set || got[0].SetBy != "Mia" || got[0].SetAt.IsZero() {
		t.Fatalf("secrets = %+v, want staging/value set by Mia", got)
	}
	if c := a.current(); c.Version != 2 || !strings.Contains(c.Text, "value: set") {
		t.Fatalf("settings after the set: %+v", c)
	}
	a.do(get("Mia", "/api/settings/versions")).has(t, http.StatusOK, "set the secret of staging/value")
	a.stagingValue(tk).has(t, http.StatusOK, firstSecret)
	a.do(secretReq(http.MethodPut, "Ken", "staging/value", secondSecret)).has(t, http.StatusOK)
	a.stagingValue(tk).has(t, http.StatusOK, secondSecret)
	if got := a.secrets("Mia"); got[0].SetBy != "Ken" {
		t.Errorf("after Ken replaced it, set by %q", got[0].SetBy)
	}
	a.do(get("Mia", "/api/settings/versions")).has(t, http.StatusOK, "replaced the secret of staging/value")
	for _, path := range []string{"/api/settings", "/api/settings/versions", "/api/settings/secrets", "/settings"} {
		a.do(get("Mia", path)).lacks(t, firstSecret, secondSecret)
	}
}

func TestDeletingASecretMakesItNotSetAndTheProxyRefusesIt(t *testing.T) {
	t.Parallel()
	a, tk := secretsApp(t)
	a.do(secretReq(http.MethodPut, "Mia", "staging/value", firstSecret)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodDelete, "Mia", "staging/value", "")).has(t, http.StatusOK)
	if c := a.current(); !strings.Contains(c.Text, "value: not set") {
		t.Fatalf("settings after the delete: %s", c.Text)
	}
	if got := a.secrets("Mia"); len(got) != 1 || got[0].Set || got[0].SetBy != "" {
		t.Errorf("secrets after the delete = %+v, want staging/value not set", got)
	}
	if v := a.stagingValue(tk); v.code != http.StatusNotFound {
		t.Errorf("the value of a deleted secret: %d %s", v.code, v.body)
	}
	a.do(get("Mia", "/api/settings/versions")).has(t, http.StatusOK, "removed the secret of staging/value")
	if got := a.do(secretReq(http.MethodDelete, "Mia", "staging/value", "")); got.code != http.StatusNotFound {
		t.Errorf("deleting a secret that is not set: %d %s", got.code, got.body)
	}
}

func TestSavingTheYAMLThatSaysSetKeepsASecretSetThroughTheAPI(t *testing.T) {
	t.Parallel()
	a, tk := secretsApp(t)
	a.do(secretReq(http.MethodPut, "Mia", "staging/value", firstSecret)).has(t, http.StatusOK)
	c := a.current()
	a.do(put("Mia", c.Version, strings.Replace(c.Text, `"GET /**"`, `"GET|POST /**"`, 1))).has(t, http.StatusOK)
	a.stagingValue(tk).has(t, http.StatusOK, firstSecret)
}

func TestOnlyASecretTheSettingsNameTakesAValue(t *testing.T) {
	t.Parallel()
	a, _ := secretsApp(t)
	for _, name := range []string{"airwallex/value", "staging/private_key"} {
		if got := a.do(secretReq(http.MethodPut, "Mia", name, firstSecret)); got.code != http.StatusNotFound {
			t.Errorf("a value for %s, which the settings do not name: %d %s", name, got.code, got.body)
		}
	}
	if got := a.do(secretReq(http.MethodPut, "Mia", "staging/value", "")); got.code != http.StatusBadRequest {
		t.Errorf("an empty value: %d %s", got.code, got.body)
	}
	if got := a.current(); got.Version != 1 {
		t.Errorf("a refused set saved v%d", got.Version)
	}
}

func TestTheAutomationUserReadsNoSecretValue(t *testing.T) {
	t.Parallel()
	a, _ := secretsApp(t)
	a.do(secretReq(http.MethodPut, "Mia", "staging/value", firstSecret)).has(t, http.StatusOK)
	for _, path := range []string{"/api/settings", "/api/settings/versions", "/api/settings/versions/2", "/api/settings/secrets", "/settings"} {
		a.do(get("agent", path)).lacks(t, firstSecret)
	}
}

func TestAServiceTokenCannotSetOrDeleteASecretAndReadsNoValue(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	ana := r.as(ana)
	ana.call(req{method: http.MethodPut, path: "/api/settings/secrets/github/webhook_secret", form: url.Values{"value": {firstSecret}}}).has(t, http.StatusOK)
	tok := ana.mint("nightly")
	for _, q := range []req{
		asService(http.MethodPut, "/api/settings/secrets/github/webhook_secret", tok, `{"value":"`+secondSecret+`"}`),
		asService(http.MethodDelete, "/api/settings/secrets/github/webhook_secret", tok, ""),
	} {
		r.do(q).has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	}
	for _, path := range []string{"/api/settings", "/api/settings/versions", "/api/settings/secrets"} {
		got := r.do(asService(http.MethodGet, path, tok, ""))
		got.has(t, http.StatusOK)
		got.lacks(t, firstSecret, secondSecret)
	}
	if got := ana.call(req{method: http.MethodGet, path: "/api/settings/secrets"}); !strings.Contains(got.body, `"set_by":"ana"`) {
		t.Errorf("the webhook secret is not listed as set by ana: %s", got.body)
	}
}

func TestTheSettingsPageListsEachSecretWithAPasswordFieldAndNoValue(t *testing.T) {
	t.Parallel()
	a, _ := secretsApp(t)
	a.do(secretReq(http.MethodPut, "Mia", "staging/value", firstSecret)).has(t, http.StatusOK)
	page := a.do(get("Mia", "/settings"))
	page.has(t, http.StatusOK, "<h2>Secrets</h2>", "<code>staging/value</code>", `type="password"`, "stored by Mia", ">Replace<", ">Delete<")
	page.lacks(t, firstSecret)
	set := a.do(hx(secretReq(http.MethodPut, "Mia", "staging/value", secondSecret)))
	set.has(t, http.StatusOK, `id="settings-secrets"`, `id="editorbox"`, `name="base" value="3"`, "value: set")
	set.lacks(t, secondSecret)
}

func TestARepoSecretIsServedOnlyToTasksOfItsRepositoryAndListsWhoSetIt(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(on(seeded("43", 2, domain.Running, "Mia"), domain.Repo{Host: "github.com", Path: "example-org/other"}))
	a.saveSpec(shopWeb, 0, fridgeSpec)
	a.do(repoSecretReq(http.MethodPut, "Mia", "quay", quayValue)).has(t, http.StatusOK)
	body := func(id string) string {
		return `{"task":"` + id + `","credential":"` + a.quayRule(tk, "41").Credential + `"}`
	}
	a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body("41"))).has(t, http.StatusOK, quayValue)
	other := a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("43", domain.BoxProxy), body("43")))
	if other.code == http.StatusOK || strings.Contains(other.body, quayValue) {
		t.Errorf("a task on another repository got shop-web's secret: %d %s", other.code, other.body)
	}
	list := a.do(get("Ken", "/api/repositories/github.com/example-org/shop-web/spec/secrets"))
	list.has(t, http.StatusOK, `"name":"quay"`, `"scope":"github.com/example-org/shop-web"`, `"set_by":"Mia"`)
	list.lacks(t, quayValue)
}
