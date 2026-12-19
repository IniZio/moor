package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

const goodDoc = `# example-org settings
# Tasks run where the GitHub App is installed, such as example-org/shop-web,
# and read their own repository, its submodules and pinned skills.
rules:
  shop-staging:
    hosts: [api.example.com]
    credential: shop-staging
    inject: {header: Authorization, form: "Bearer {secret}"}
    allow:
      - "GET /**"
`

const typedSecret = "hunter2-token-9f3a"

type saveBody struct {
	Base int    `json:"base"`
	Text string `json:"text"`
	Note string `json:"note,omitempty"`
}

func put(person string, base int, text string) req {
	b, _ := json.Marshal(saveBody{Base: base, Text: text})
	return req{method: http.MethodPut, path: "/api/settings", person: person, json: true, body: string(b)}
}

func hx(r req) req {
	r.headers = map[string]string{"HX-Request": "true"}
	return r
}

func putForm(person string, base string, text string) req {
	return hx(req{method: http.MethodPut, path: "/api/settings", person: person, form: url.Values{"base": {base}, "text": {text}}})
}

type current struct {
	Version int    `json:"version"`
	Text    string `json:"text"`
}

func (a *app) current() current {
	a.t.Helper()
	r := a.do(get("Mia", "/api/settings"))
	var c current
	if err := json.Unmarshal([]byte(r.body), &c); err != nil || r.code != http.StatusOK {
		a.t.Fatalf("current: %d %q %v", r.code, r.body, err)
	}
	return c
}

func TestBeforeAnySaveTheEditorHoldsTheInitialTextAndItSavesAsIs(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	if c := a.current(); c.Version != 0 || c.Text != settings.InitialText {
		t.Fatalf("current = %+v", c)
	}
	a.do(put("Mia", 0, settings.InitialText)).has(t, http.StatusOK, `"version":1`)
}

func TestASavedDocumentIsReadBackWithItsVersionAndHistory(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, goodDoc)).has(t, http.StatusOK, `"version":1`, `"unchanged":false`)
	c := a.current()
	if c.Version != 1 || c.Text != goodDoc {
		t.Fatalf("current = %+v", c)
	}
	a.do(put("Ken", 1, strings.Replace(c.Text, `- "GET /**"`, `- "GET|POST /**"`, 1))).has(t, http.StatusOK, `"version":2`)
	var versions []struct {
		Version int    `json:"version"`
		SavedBy string `json:"saved_by"`
		Diff    []struct{ Kind, Text string }
	}
	r := a.do(get("Mia", "/api/settings/versions"))
	r.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(r.body), &versions); err != nil || len(versions) != 2 {
		t.Fatalf("versions = %q, %v", r.body, err)
	}
	if versions[0].Version != 2 || versions[0].SavedBy != "Ken" || versions[1].SavedBy != "Mia" {
		t.Errorf("versions = %+v", versions)
	}
	added, removed := diffLines(versions[0].Diff)
	if len(added) != 1 || !strings.Contains(added[0], "GET|POST") || len(removed) != 1 || strings.Contains(removed[0], "POST") {
		t.Errorf("diff of v2: +%q -%q", added, removed)
	}
}

func diffLines(diff []struct{ Kind, Text string }) (added, removed []string) {
	for _, l := range diff {
		switch l.Kind {
		case "added":
			added = append(added, l.Text)
		case "removed":
			removed = append(removed, l.Text)
		}
	}
	return added, removed
}

func TestSavingTheTextYouReadBackChangesNothing(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, goodDoc)).has(t, http.StatusOK)
	c := a.current()
	a.do(put("Mia", 1, c.Text)).has(t, http.StatusOK, `"version":1`, `"unchanged":true`)
	a.do(putForm("Mia", "1", c.Text)).has(t, http.StatusOK, "No changes to save.")
	if got := a.current(); got.Version != 1 {
		t.Errorf("an unchanged save made v%d", got.Version)
	}
}

func TestASaveFromAnOldVersionIsRefused(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(put("Mia", 0, goodDoc)).has(t, http.StatusOK)
	a.do(put("Ken", 0, goodDoc+"# more\n")).has(t, http.StatusConflict, `"newest":1`)
	a.do(putForm("Ken", "0", goodDoc+"# more\n")).has(t, http.StatusConflict, "Not saved. Someone saved v1 while you were editing.")
	if got := a.current(); got.Version != 1 || strings.Contains(got.Text, "more") {
		t.Errorf("a stale save changed the document: %+v", got)
	}
}

func TestAnInvalidDocumentGetsItsLineErrorsAndSavesNothing(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	bad := strings.Replace(goodDoc, "hosts: [api.example.com]", "hosts: [api_example.com]", 1)
	r := a.do(put("Mia", 0, bad))
	r.has(t, http.StatusUnprocessableEntity, `"line":6`, "host")
	r.lacks(t, "bad settings:")
	h := a.do(putForm("Mia", "0", bad))
	h.has(t, http.StatusUnprocessableEntity, "Not saved. Fix the problem named above the editor.", `data-lines="6"`, "Line 6: host", `hx-swap-oob`)
	if h.header.Get("HX-Reswap") != "none" {
		t.Errorf("a refused save must leave the editor as it is, HX-Reswap = %q", h.header.Get("HX-Reswap"))
	}
	broken := a.do(put("Mia", 0, "rules: [\n"))
	broken.has(t, http.StatusUnprocessableEntity, `"line"`)
	if got := a.current(); got.Version != 0 {
		t.Errorf("a refused save made v%d", got.Version)
	}
}

func TestASyntaxErrorSaysNearLine(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	r := a.do(hx(req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", form: url.Values{"base": {"0"}, "text": {"rules: [\n"}}}))
	r.has(t, http.StatusOK, "Near line ")
	r.lacks(t, ">Line ", " Line 1:")
}

func TestTheEditorShowsNoChangeTintUntilAVersionIsSaved(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(get("Mia", "/settings/yaml")).lacks(t, "data-diff")
	a.do(putForm("Mia", "0", goodDoc))
	a.do(get("Mia", "/settings/yaml")).has(t, http.StatusOK, "data-diff")
}

func TestAProblemLineIsShortAndItsHintIsOnASecondLine(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	bad := strings.Replace(goodDoc, "- \"GET /**\"", "- PATCH", 1)
	r := a.do(hx(req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", form: url.Values{"base": {"0"}, "text": {bad}}}))
	r.has(t, http.StatusOK, "Line 10: PATCH names no path. Nothing is saved while a problem stands.", `<span class="mo-st-hint">An entry is`)
	r.lacks(t, "names no path: an entry")
	j := a.do(put("Mia", 0, bad))
	j.has(t, http.StatusUnprocessableEntity, `"message":"PATCH names no path"`, `"hint":"an entry is`)
}

func TestTheLiveCheckListsTheLinesWithoutSaving(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	bad := strings.Replace(goodDoc, "hosts: [api.example.com]", "hosts: [api_example.com]", 1)
	form := url.Values{"base": {"0"}, "text": {bad}}
	r := a.do(hx(req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", form: form}))
	r.has(t, http.StatusOK, `id="errs"`, `data-lines="6"`, "Line 6: host", "1 problem", `disabled hx-swap-oob="true">Save v1`)
	ok := a.do(hx(req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", form: url.Values{"base": {"0"}, "text": {goodDoc}}}))
	ok.has(t, http.StatusOK, `id="errs"`)
	ok.lacks(t, "Line 6", "disabled")
	if got := a.current(); got.Version != 0 {
		t.Errorf("a check saved v%d", got.Version)
	}
}

func (a *app) requireSealed(key, want string) {
	a.t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, a.dsn)
	if err != nil {
		a.t.Fatal(err)
	}
	defer db.Close()
	sec, err := db.Secret(ctx, key)
	if err != nil {
		a.t.Fatalf("secret of %q: %v", key, err)
	}
	if strings.Contains(string(sec.Ciphertext), want) {
		a.t.Error("the stored value is not encrypted")
	}
	box, err := secretbox.New(a.key)
	if err != nil {
		a.t.Fatal(err)
	}
	plain, err := box.Open(sec.Ciphertext, sec.KeyID)
	if err != nil || string(plain) != want {
		a.t.Errorf("the stored value opens to %q, %v, want %q", plain, err, want)
	}
}

func TestTheOldKeysAreRefusedWithTheNewOnesNamed(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	r := a.do(put("Mia", 0, "# settings\nallow:\n  - api.example.com:443 GET\n"))
	r.has(t, http.StatusUnprocessableEntity, `"line":2`, "rules")
}

func TestABadProtectedBranchIsRefusedWithItsLine(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	r := a.do(put("Mia", 0, "# settings\nprotected_branches:\n  - main\n  - not a branch\n"))
	r.has(t, http.StatusUnprocessableEntity, `"line":4`, "not a branch")
}

func TestTheInitialTextWritesThePresetOutInFull(t *testing.T) {
	t.Parallel()
	doc, err := yamlfile.ParseSettings([]byte(settings.InitialText))
	if err != nil || !slices.Equal(doc.Settings().ProtectedBranches, domain.PresetBranches()) {
		t.Fatalf("%v, %v", err, doc.Settings().ProtectedBranches)
	}
}

func TestTheSettingsPageAndItsFragments(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	page := a.do(get("Mia", "/settings/yaml"))
	page.has(t, http.StatusOK, "# Branches no task may push to.", `name="base" value="0"`, `aria-label="Settings document"`, "Save v1")
	saved := a.do(putForm("Mia", "0", goodDoc))
	saved.has(t, http.StatusOK, "Saved v1. Running tasks use it from now on.")
	if saved.header.Get("HX-Trigger") != "settings-saved" {
		t.Errorf("a save must tell the open section to draw itself again, HX-Trigger = %q", saved.header.Get("HX-Trigger"))
	}
	a.do(get("Mia", "/settings/yaml")).has(t, http.StatusOK, `name="base" value="1"`, "Save v2", "v1 · saved by Mia today")
	a.do(get("Mia", "/settings/history")).has(t, http.StatusOK, "v1", ">current<", ">Mia</span>")
	a.do(get("Mia", "/api/settings/versions/1")).has(t, http.StatusOK, `"version":1`, `"text":"rules:"`)
	a.do(get("Mia", "/api/settings/versions/9")).has(t, http.StatusNotFound)
	a.do(get("Mia", "/api/settings/versions/x")).has(t, http.StatusNotFound)
}

func TestTheRowsSaveOntoTheStoredDocumentAndKeepWhatTheyDoNotShow(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(putForm("Mia", "0", goodDoc)).has(t, http.StatusOK, "Saved v1.")
	a.do(get("Mia", "/settings/network")).has(t, http.StatusOK, `name="rule" value="shop-staging" checked`, `<span class="mo-mono">shop-staging</span>`, ">GET<")
	row := func(form url.Values) req {
		return hx(req{method: http.MethodPut, path: "/api/settings", person: "Mia", form: form})
	}
	a.do(row(url.Values{"form": {"general"}, "base": {"1"}, "harness": {"grok"}})).has(t, http.StatusOK, "Saved v2.")
	a.do(get("Mia", "/settings")).has(t, http.StatusOK, `<option value="grok" selected>grok</option>`)
	a.do(row(url.Values{
		"form": {"network"}, "base": {"2"}, "branch": {"main"}, "preset": {"none"}, "rule": {"shop-staging"}, "newhost": {"registry.npmjs.org"}, "newmeth": {"GET"},
	})).has(t, http.StatusOK, "Saved v3.")
	text := a.current().Text
	for _, want := range []string{"# example-org settings", "harness: grok", "- main", "preset_hosts: []", `form: "Bearer {secret}"`, "registry.npmjs.org:", `"GET /**"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("v3 lacks %q:\n%s", want, text)
		}
	}
	a.do(row(url.Values{"form": {"network"}, "base": {"3"}, "branch": {"main"}, "preset": {"none"}, "rule": {"registry.npmjs.org"}})).has(t, http.StatusOK, "Saved v4.")
	if text := a.current().Text; strings.Contains(text, "shop-staging:") || !strings.Contains(text, "# example-org settings") {
		t.Fatalf("v4 kept the removed host or lost a comment:\n%s", text)
	}
}

func TestBadBodiesAreRefusedPlainly(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(req{method: http.MethodPut, path: "/api/settings", person: "Mia", json: true, body: "{"}).has(t, http.StatusBadRequest)
	a.do(putForm("Mia", "x", goodDoc)).has(t, http.StatusBadRequest)
	a.do(putForm("Mia", "-1", goodDoc)).has(t, http.StatusBadRequest)
}

func TestACrossSitePostIsRefusedAndASameSiteOneIsNot(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for name, headers := range map[string]map[string]string{
		"fetch metadata": {"Sec-Fetch-Site": "cross-site"},
		"foreign origin": {"Origin": "https://evil.example"},
	} {
		r := put("Mia", 0, goodDoc)
		r.headers = headers
		if got := a.do(r); got.code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, got.code)
		}
		c := req{method: http.MethodPost, path: "/api/settings/check", person: "Mia", json: true, body: "{}", headers: headers}
		if got := a.do(c); got.code != http.StatusForbidden {
			t.Errorf("%s check: status %d, want 403", name, got.code)
		}
	}
	if got := a.current(); got.Version != 0 {
		t.Fatalf("a cross-site save made v%d", got.Version)
	}
	same := put("Mia", 0, goodDoc)
	same.headers = map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://example.com"}
	a.do(same).has(t, http.StatusOK)
}

func TestAStoredDocumentThatStillListsRepositoriesLoadsAndItsNextSaveDropsThem(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	old := "repositories:\n  - example-org/shop-web\nrules:\n  fonts:\n    hosts: [fonts.example.com]\n    allow: [\"GET /css\"]\n"
	db, err := store.Open(context.Background(), a.dsn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SaveSettings(context.Background(), domain.SettingsWrite{Text: old, By: "Mia", At: time.Now()})
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	a.seed(seeded("41", 1, domain.Running, "Mia"))
	a.do(asProxy(http.MethodGet, "/internal/policy/41", newTokens(a.key).mint("41", domain.BoxProxy), "")).has(t, http.StatusOK, `"fonts.example.com"`)
	saved := a.do(put("Mia", 1, old))
	saved.has(t, http.StatusOK, `"version":2`, `"dropped":"repositories is no longer used, so it was left out: tasks run on the repositories the GitHub App is installed on."`)
	if got := a.current(); strings.Contains(got.Text, "repositories") || !strings.Contains(got.Text, "fonts.example.com") {
		t.Errorf("v%d holds %q", got.Version, got.Text)
	}
	a.do(put("Mia", 2, a.current().Text)).lacks(t, "dropped")
}
