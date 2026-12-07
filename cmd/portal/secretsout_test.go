package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// secretRefusal is what a save of a document with a secret field in it answers.
const secretRefusal = "Secrets are set in the Secrets list, not in this document."

// shopDoc is the settings of one rule whose credential, shop, has no entry under credentials: its secret is shop/value.
const shopDoc = `# shop settings
rules:
  shop:
    hosts: [api.example.com]
    credential: shop
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**"]
`

// npmDoc names no credential at all.
const npmDoc = `rules:
  npm:
    hosts: [registry.npmjs.org]
    allow: ["GET /**"]
`

// setSecrets stores each value under its key through the Secrets API, as a person does.
func (a *app) setSecrets(values map[string]string) {
	a.t.Helper()
	for key, value := range values {
		a.do(secretReq(http.MethodPut, "Mia", key, value)).has(a.t, http.StatusOK)
	}
}

func shopApp(t *testing.T) (*app, tokens) {
	t.Helper()
	a := newApp(t, func(c *config) { c.publicURL = "https://portal.example.com" })
	a.seed(seeded("41", 1, domain.Running, "Mia"))
	return a, newTokens(a.key)
}

func (a *app) shopValue(tk tokens) reply {
	return a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), `{"task":"41","credential":"shop"}`))
}

func (a *app) policyVersion(tk tokens) int {
	a.t.Helper()
	got := a.do(asProxy(http.MethodGet, "/internal/policy/41", tk.mint("41", domain.BoxProxy), ""))
	var p struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(got.body), &p); err != nil || got.code != http.StatusOK {
		a.t.Fatalf("policy: %d %s %v", got.code, got.body, err)
	}
	return p.Version
}

func TestADocumentWithASecretFieldIsRefusedAndTheValueIsKeptNowhere(t *testing.T) {
	t.Parallel()
	a, _ := shopApp(t)
	for name, doc := range map[string]string{
		"a typed value":      "credentials:\n  shop:\n    value: " + typedSecret + "\n" + shopDoc,
		"the word set":       "credentials:\n  shop:\n    value: set\n" + shopDoc,
		"the words not set":  "credentials:\n  shop:\n    value: not set\n" + shopDoc,
		"an App private key": "credentials:\n  github:\n    github_app: {app_id: 7, private_key: " + typedSecret + "}\n" + npmDoc,
		"an App hook secret": "credentials:\n  github:\n    github_app: {app_id: 7, webhook_secret: " + typedSecret + "}\n" + npmDoc,
	} {
		got := a.do(put("Mia", 0, doc))
		got.has(t, http.StatusUnprocessableEntity, secretRefusal)
		got.lacks(t, typedSecret)
		form := a.do(putForm("Mia", "0", doc))
		form.has(t, http.StatusUnprocessableEntity, secretRefusal)
		form.lacks(t, typedSecret)
		check := a.do(req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", json: true, body: mustJSONOf(saveBody{Text: doc})})
		check.has(t, http.StatusOK, secretRefusal)
		check.lacks(t, typedSecret)
		if c := a.current(); c.Version != 0 {
			t.Fatalf("%s: a refused document saved v%d", name, c.Version)
		}
	}
	if got := a.secrets("Mia"); slices.ContainsFunc(got, func(s listedSecret) bool { return s.Set }) {
		t.Errorf("a refused document stored secrets: %+v", got)
	}
	for _, path := range []string{"/api/settings", "/api/settings/versions", "/api/settings/secrets", "/settings"} {
		a.do(get("Mia", path)).lacks(t, typedSecret)
	}
}

func TestARefusedSecretFieldReachesNoLogLine(t *testing.T) { //nolint:paralleltest // sets the process-wide log and slog output
	var logs bytes.Buffer
	log.SetOutput(&logs)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { log.SetOutput(os.Stderr); slog.SetDefault(prev) })
	a, _ := shopApp(t)
	doc := "credentials:\n  shop:\n    value: " + typedSecret + "\n" + shopDoc
	a.do(put("Mia", 0, doc)).has(t, http.StatusUnprocessableEntity, secretRefusal)
	a.do(putForm("Mia", "0", doc)).has(t, http.StatusUnprocessableEntity, secretRefusal)
	spec := "secrets:\n  quay:\n    hosts: [quay.io]\n    secret: " + typedSecret + "\n    send: {basic_user: u}\n    allow: [\"GET /**\"]\n"
	a.do(specPut(0, spec)).has(t, http.StatusUnprocessableEntity, secretRefusal)
	if strings.Contains(logs.String(), typedSecret) {
		t.Errorf("the log holds the typed secret: %s", logs.String())
	}
}

func TestARuleNamingAnUnsetSecretSavesWithANoticeAndTheProxyGetsNoValue(t *testing.T) {
	t.Parallel()
	a, tk := shopApp(t)
	a.do(put("Mia", 0, shopDoc)).has(t, http.StatusOK, `"version":1`)
	a.do(get("Mia", "/settings/connections")).has(t, http.StatusOK, "shop/value", "Missing", "Used for api.example.com", "Needs setup", "Keys are stored sealed: a task uses a key without ever seeing it.")
	if v := a.shopValue(tk); v.code != http.StatusNotFound {
		t.Errorf("the value of an unset secret: %d %s", v.code, v.body)
	}
	a.do(secretReq(http.MethodPut, "Mia", "shop/value", firstSecret)).has(t, http.StatusOK)
	a.shopValue(tk).has(t, http.StatusOK, firstSecret)
	stored := a.do(get("Mia", "/settings/connections"))
	stored.has(t, http.StatusOK, "Connected")
	stored.lacks(t, firstSecret)
}

func TestASecretSetBeforeAnyRuleNamesItIsInjectedOnceOneDoesAndOutlivesTheRule(t *testing.T) {
	t.Parallel()
	a, tk := shopApp(t)
	a.do(put("Mia", 0, npmDoc)).has(t, http.StatusOK)
	a.do(secretReq(http.MethodPut, "Mia", "shop/value", firstSecret)).has(t, http.StatusOK)
	if got := a.secrets("Ken"); len(got) != 1 || got[0].Name != "shop/value" || !got[0].Set {
		t.Fatalf("secrets = %+v, want shop/value set", got)
	}
	a.do(put("Mia", 1, shopDoc)).has(t, http.StatusOK)
	a.shopValue(tk).has(t, http.StatusOK, firstSecret)
	a.do(put("Mia", 2, npmDoc)).has(t, http.StatusOK)
	if got := a.secrets("Ken"); len(got) != 1 || got[0].Name != "shop/value" || !got[0].Set {
		t.Fatalf("after the rule went, secrets = %+v, want shop/value still set", got)
	}
	if v := a.shopValue(tk); v.code != http.StatusNotFound {
		t.Errorf("the value with no rule naming it: %d %s", v.code, v.body)
	}
	a.do(put("Mia", 3, shopDoc)).has(t, http.StatusOK)
	a.shopValue(tk).has(t, http.StatusOK, firstSecret)
}

func TestSettingReplacingAndDeletingASecretSavesNoVersionButMovesThePolicy(t *testing.T) {
	t.Parallel()
	a, tk := shopApp(t)
	a.do(put("Mia", 0, shopDoc)).has(t, http.StatusOK)
	before := a.policyVersion(tk)
	a.do(secretReq(http.MethodPut, "Mia", "shop/value", firstSecret)).has(t, http.StatusOK)
	set := a.policyVersion(tk)
	a.do(secretReq(http.MethodPut, "Ken", "shop/value", secondSecret)).has(t, http.StatusOK)
	replaced := a.policyVersion(tk)
	a.shopValue(tk).has(t, http.StatusOK, secondSecret)
	a.do(secretReq(http.MethodDelete, "Mia", "shop/value", "")).has(t, http.StatusOK)
	deleted := a.policyVersion(tk)
	if before >= set || set >= replaced || replaced >= deleted {
		t.Errorf("policy versions %d, %d, %d, %d, want each write to move it on", before, set, replaced, deleted)
	}
	if c := a.current(); c.Version != 1 {
		t.Errorf("the secret writes saved v%d", c.Version)
	}
	var vs []json.RawMessage
	if err := json.Unmarshal([]byte(a.do(get("Mia", "/api/settings/versions")).body), &vs); err != nil || len(vs) != 1 {
		t.Errorf("versions = %d, %v, want 1", len(vs), err)
	}
}

// oldDoc is a document as the portal stored it while secrets were written into it as set or not set.
const oldDoc = `# shop settings
credentials:
  shop:
    # The staging key.
    value: set
  github:
    github_app: {app_id: 7, private_key: not set, webhook_secret: not set}
rules:
  # The shop's staging API.
  shop:
    hosts: [api.example.com]
    credential: shop
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow: ["GET /**"]
`

func TestAStoredDocumentWithSecretFieldsStillServesAndOpensInTheNewShape(t *testing.T) {
	t.Parallel()
	a, tk := shopApp(t)
	if _, err := a.store().SaveSettings(context.Background(), domain.SettingsWrite{Base: 0, Text: oldDoc, By: "Mia", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	a.do(secretReq(http.MethodPut, "Mia", "shop/value", firstSecret)).has(t, http.StatusOK)
	a.shopValue(tk).has(t, http.StatusOK, firstSecret)
	c := a.current()
	if c.Version != 1 || strings.Contains(c.Text, "value:") || strings.Contains(c.Text, "private_key") || !strings.Contains(c.Text, "# The shop's staging API.") || !strings.Contains(c.Text, "# The staging key.") || !strings.Contains(c.Text, "app_id: 7") {
		t.Fatalf("current = %+v, want v1 with no secret field and the comments kept", c)
	}
	a.do(get("Mia", "/api/settings/versions/1")).has(t, http.StatusOK, "value: set")
	a.do(get("Mia", "/api/settings/versions")).has(t, http.StatusOK, "value: set")
	a.do(hx(get("Mia", "/api/settings/versions/1"))).has(t, http.StatusOK, "value: set")
	a.do(put("Mia", 1, c.Text)).has(t, http.StatusOK, `"version":2`)
	a.do(put("Mia", 2, c.Text)).has(t, http.StatusOK, `"unchanged":true`)
	a.do(put("Mia", 2, strings.Replace(c.Text, `"GET /**"`, `"GET|POST /**"`, 1))).has(t, http.StatusOK, `"version":3`)
	a.shopValue(tk).has(t, http.StatusOK, firstSecret)
}

// oldSpec is a repository spec as the portal stored it while a secrets block said secret: stored.
const oldSpec = `secrets:
  quay:
    hosts: [quay.io]
    secret: stored
    send: {basic_user: "oursky+smartfridge"}
    allow: ["GET /v2/oursky/**"]
`

func specPut(base int, text string) req {
	return req{method: http.MethodPut, path: "/api/repositories/github.com/example-org/shop-web/spec", person: "Mia", json: true, body: mustJSONOf(saveBody{Base: base, Text: text})}
}

func mustJSONOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestARepoSpecWithTheSecretKeyIsReadButRefusedAtSave(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, oldSpec)
	a.do(repoSecretReq(http.MethodPut, "Mia", "quay", quayValue)).has(t, http.StatusOK)
	body := `{"task":"41","credential":"` + a.quayRule(tk, "41").Credential + `"}`
	a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body)).has(t, http.StatusOK, quayValue)
	spec := a.do(get("Mia", "/api/repositories/github.com/example-org/shop-web/spec"))
	spec.has(t, http.StatusOK, `"version":1`)
	spec.lacks(t, "secret: stored")
	a.do(specPut(1, oldSpec+"setup: make setup\n")).has(t, http.StatusUnprocessableEntity, secretRefusal)
	a.do(specPut(1, strings.Replace(oldSpec, "    secret: stored\n", "", 1))).has(t, http.StatusOK)
	a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body)).has(t, http.StatusOK, quayValue)
}

func TestARepoSecretWriteSavesNoSpecVersionAndOutlivesItsBlock(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.saveSpec(shopWeb, 0, fridgeSpec)
	a.do(repoSecretReq(http.MethodPut, "Mia", "quay", quayValue)).has(t, http.StatusOK)
	a.do(get("Mia", "/api/repositories/github.com/example-org/shop-web/spec")).has(t, http.StatusOK, `"version":1`)
	a.saveSpec(shopWeb, 1, "setup: make setup\n")
	a.do(get("Ken", "/api/repositories/github.com/example-org/shop-web/spec/secrets")).has(t, http.StatusOK, `"name":"quay"`, `"set":true`)
	a.saveSpec(shopWeb, 2, fridgeSpec)
	body := `{"task":"41","credential":"` + a.quayRule(tk, "41").Credential + `"}`
	a.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body)).has(t, http.StatusOK, quayValue)
}
