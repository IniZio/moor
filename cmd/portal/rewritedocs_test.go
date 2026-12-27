package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// wantRewriteBy and wantRewriteNote are who and why of the version a start saves for a document still in the old form.
const (
	wantRewriteBy   = domain.Person("service:secrets-out")
	wantRewriteNote = "Rewritten without its secret fields. Key values are set in Connections or on the Keys tab of a repository, and no value changed."
)

// startPortalOn builds one more portal on the database of a, as a replica starting does, and gives the error it met.
func startPortalOn(a *app) error {
	cfg := config{listen: "127.0.0.1:0", database: a.dsn, userHeader: userHeader, orgName: "example-org", secretKey: a.key, publicURL: "https://portal.example.com"}
	_, closeApp, err := build(context.Background(), cfg)
	if err != nil {
		return err
	}
	a.t.Cleanup(closeApp)
	return nil
}

// restart starts one more portal on the database of a and gives it.
func restart(a *app) *app {
	a.t.Helper()
	return newAppOn(a.t, a.dsn, func(c *config) { c.publicURL = "https://portal.example.com" })
}

func (a *app) settingsVersions() []domain.SettingsVersion {
	a.t.Helper()
	vs, err := a.store().SettingsVersions(context.Background())
	if err != nil {
		a.t.Fatal(err)
	}
	return vs
}

func (a *app) specVersions() []domain.SettingsVersion {
	a.t.Helper()
	vs, err := a.store().RepoSpecVersions(context.Background(), domain.RepoSettings(shopWeb))
	if err != nil {
		a.t.Fatal(err)
	}
	return vs
}

func (a *app) specText() string {
	a.t.Helper()
	r := a.do(get("Mia", "/api/repositories/github.com/example-org/shop-web/spec"))
	var c current
	if err := json.Unmarshal([]byte(r.body), &c); err != nil || r.code != http.StatusOK {
		a.t.Fatalf("spec: %d %q %v", r.code, r.body, err)
	}
	return c.Text
}

func (a *app) storeOld(settingsText, specText string) {
	a.t.Helper()
	if settingsText != "" {
		if _, err := a.store().SaveSettings(context.Background(), domain.SettingsWrite{Base: len(a.settingsVersions()), Text: settingsText, By: "Mia", At: time.Now()}); err != nil {
			a.t.Fatal(err)
		}
	}
	if specText != "" {
		a.saveSpec(shopWeb, len(a.specVersions()), specText)
	}
}

func isRewrite(v domain.SettingsVersion, text string) bool {
	return v.SavedBy == wantRewriteBy && v.Note == wantRewriteNote && v.Text == text
}

func TestAStartSavesAnOldFormSettingsDocumentOnceInTheNewForm(t *testing.T) {
	t.Parallel()
	a, tk := shopApp(t)
	a.do(secretReq(http.MethodPut, "Mia", "shop/value", firstSecret)).has(t, http.StatusOK)
	a.storeOld(oldDoc, "")
	shown, listed := a.current().Text, a.secrets("Mia")
	b := restart(a)
	vs := a.settingsVersions()
	if len(vs) != 2 || vs[1].Text != oldDoc || vs[1].SavedBy != "Mia" {
		t.Fatalf("versions %+v, want the old v1 kept under a new v2", vs)
	}
	if !isRewrite(vs[0], shown) || strings.Contains(vs[0].Text, "value:") || !strings.Contains(vs[0].Text, "# The staging key.") {
		t.Fatalf("v2 = %+v, want the text the editor showed, %q, by %s noting why", vs[0], shown, wantRewriteBy)
	}
	if got := b.secrets("Mia"); !reflect.DeepEqual(got, listed) {
		t.Errorf("secrets %+v after the start, want %+v", got, listed)
	}
	b.shopValue(tk).has(t, http.StatusOK, firstSecret)
	if r := rulesFor(b.boxPolicy(tk, "41"), "api.example.com"); len(r) != 1 || r[0].Inject == nil || !r[0].Set {
		t.Errorf("api.example.com rules %+v, want one that injects the stored secret", r)
	}
	restart(a)
	if n := len(a.settingsVersions()); n != 2 {
		t.Errorf("a second start left %d versions, want 2", n)
	}
}

func TestAStartSavesAnOldFormRepoSpecOnceInTheNewForm(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.storeOld("", oldSpec)
	a.do(repoSecretReq(http.MethodPut, "Mia", "quay", quayValue)).has(t, http.StatusOK)
	shown := a.specText()
	listed := a.do(get("Mia", "/api/repositories/github.com/example-org/shop-web/spec/secrets")).body
	b := restart(a)
	vs := a.specVersions()
	if len(vs) != 2 || vs[1].Text != oldSpec || vs[1].SavedBy != "Mia" {
		t.Fatalf("versions %+v, want the old v1 kept under a new v2", vs)
	}
	if !isRewrite(vs[0], shown) || strings.Contains(vs[0].Text, "secret:") {
		t.Fatalf("v2 = %+v, want the text the editor showed, %q, by %s noting why", vs[0], shown, wantRewriteBy)
	}
	b.do(get("Mia", "/api/repositories/github.com/example-org/shop-web/spec/secrets")).has(t, http.StatusOK, listed)
	body := `{"task":"41","credential":"` + b.quayRule(tk, "41").Credential + `"}`
	b.do(asProxy(http.MethodPost, "/internal/credentials/value", tk.mint("41", domain.BoxProxy), body)).has(t, http.StatusOK, quayValue)
	restart(a)
	if n := len(a.specVersions()); n != 2 {
		t.Errorf("a second start left %d spec versions, want 2", n)
	}
	if n := len(a.settingsVersions()); n != 1 {
		t.Errorf("the new-form settings have %d versions, want 1", n)
	}
}

func TestTwoPortalsStartingTogetherSaveOneNewFormVersionOfEach(t *testing.T) {
	t.Parallel()
	a, _ := shopApp(t)
	a.storeOld(oldDoc, oldSpec)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = startPortalOn(a) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("starts: %v", errs)
	}
	if s, r := a.settingsVersions(), a.specVersions(); len(s) != 2 || len(r) != 2 || s[0].SavedBy != wantRewriteBy || r[0].SavedBy != wantRewriteBy {
		t.Errorf("settings versions %+v, spec versions %+v, want one rewrite of each", s, r)
	}
}

func TestAStartLeavesNewFormDocumentsAsTheyAre(t *testing.T) {
	t.Parallel()
	a, _ := shopApp(t)
	typed := "rules:\n  shop:   # spaced as typed\n    hosts:    [api.example.com]\n    credential: shop\n    inject: {header: Authorization, form: \"Bearer {secret}\"}\n    allow: [\"GET /**\"]\n"
	a.storeOld(typed, fridgeSpec)
	restart(a)
	if s, r := a.settingsVersions(), a.specVersions(); len(s) != 1 || len(r) != 1 || s[0].Text != typed || r[0].Text != fridgeSpec {
		t.Errorf("settings versions %+v, spec versions %+v, want each v1 alone and unchanged", s, r)
	}
}
