package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

type memSpecs struct {
	versions []domain.SettingsVersion
	values   map[string]string
}

func (m *memSpecs) Secrets(context.Context, domain.Repo) ([]domain.SecretChip, error) {
	out := []domain.SecretChip{{Name: "quay"}}
	if _, ok := m.values["quay"]; ok {
		out[0].SetAt = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	}
	return out, nil
}

func (m *memSpecs) SetSecret(_ context.Context, in domain.RepoSecretSet) error {
	if m.values == nil {
		m.values = map[string]string{}
	}
	m.values[in.Name] = in.Value
	return nil
}

func (m *memSpecs) RemoveSecret(_ context.Context, in domain.RepoSecretSet) error {
	if _, ok := m.values[in.Name]; !ok {
		return domain.ErrNotFound
	}
	delete(m.values, in.Name)
	return nil
}

func (m *memSpecs) Remove(context.Context, domain.Repo) error {
	if len(m.versions) == 0 {
		return domain.ErrNotFound
	}
	m.versions = nil
	return nil
}

func (m *memSpecs) Current(context.Context, domain.Repo) (domain.SettingsVersion, error) {
	if len(m.versions) == 0 {
		return domain.SettingsVersion{}, nil
	}
	return m.versions[len(m.versions)-1], nil
}

func (m *memSpecs) Check(_ context.Context, text string) ([]domain.SettingsProblem, error) {
	if strings.Contains(text, "bad") {
		return []domain.SettingsProblem{{Line: 1, Message: "bad line"}}, nil
	}
	return nil, nil
}

func (m *memSpecs) AllowBlocked(context.Context, []domain.BlockedID, domain.Person) (domain.RepoSpecAllow, error) {
	return domain.RepoSpecAllow{}, domain.ErrNotFound
}

func (m *memSpecs) OrgRules(context.Context) (func(string, int) string, error) {
	return func(string, int) string { return "" }, nil
}

func (m *memSpecs) Save(_ context.Context, in domain.RepoSpecSave) (domain.SettingsSaved, error) {
	if in.Base != len(m.versions) {
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: len(m.versions)}
	}
	if p, _ := m.Check(context.Background(), in.Text); len(p) > 0 {
		return domain.SettingsSaved{}, &domain.InvalidSettingsError{Problems: p}
	}
	v := domain.SettingsVersion{N: in.Base + 1, Text: in.Text, Note: in.Note, SavedBy: in.By, SavedAt: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)}
	m.versions = append(m.versions, v)
	return domain.SettingsSaved{Version: v}, nil
}

func (m *memSpecs) DiffFrom(context.Context, domain.Repo, int, string) ([]domain.DiffLine, error) {
	return nil, nil
}

func (m *memSpecs) ToolsChanged(context.Context, domain.Repo, int, string) (bool, error) {
	return false, nil
}

func (m *memSpecs) History(context.Context, domain.Repo) ([]domain.SettingsEntry, error) {
	var out []domain.SettingsEntry
	for i := len(m.versions) - 1; i >= 0; i-- {
		out = append(out, domain.SettingsEntry{SettingsVersion: m.versions[i], Diff: []domain.DiffLine{{Kind: domain.DiffAdded, Text: m.versions[i].Text}}})
	}
	return out, nil
}

const specPath = "/api/repositories/github.com/oursky/shop/spec"

var specRepo = domain.Repo{Host: "github.com", Path: "oursky/shop"}

// specRig serves the spec routes to person, who reaches the repository with push or read only.
func specRig(person domain.Person, push bool) (http.Handler, *memSpecs) {
	specs := &memSpecs{}
	s := &server{deps: Deps{RepoSpecs: specs}}
	r := chi.NewRouter()
	sight := domain.SightOf(domain.Reach{Repos: []domain.RepoAccess{{Repo: specRepo, Push: push}}, FetchedAt: time.Now()}, "GitHub", time.Now())
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), personKey{}, person)
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sightKey{}, sight)))
		})
	})
	s.repoSpecRoutes(r)
	return r, specs
}

func call(h http.Handler, method, target string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func put(h http.Handler, base, text string) *httptest.ResponseRecorder {
	return call(h, http.MethodPut, specPath, url.Values{"base": {base}, "text": {text}})
}

func TestASavedRepoSpecIsReadBackAndVersioned(t *testing.T) {
	h, _ := specRig("mia", true)
	var got struct {
		Version int
		Text    string
	}
	if w := call(h, http.MethodGet, specPath, nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Version != 0 || got.Text != "" {
		t.Fatalf("a repository with no spec: %d %s", w.Code, w.Body)
	}
	if w := put(h, "0", "setup: make\n"); w.Code != 200 {
		t.Fatalf("first save: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodGet, specPath, nil); json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Version != 1 || got.Text != "setup: make\n" {
		t.Fatalf("after the save: %s", w.Body)
	}
	var versions []jsonVersion
	if w := call(h, http.MethodGet, specPath+"/versions", nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &versions) != nil || len(versions) != 1 || versions[0].Version != 1 || versions[0].SavedBy != "mia" {
		t.Fatalf("versions: %d %s", w.Code, w.Body)
	}
}

func TestASaveOnAnOlderVersionAnswers409WithTheNewest(t *testing.T) {
	h, _ := specRig("mia", true)
	put(h, "0", "setup: a\n")
	put(h, "1", "setup: b\n")
	w := put(h, "1", "setup: c\n")
	var got struct{ Newest int }
	if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Newest != 2 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAnInvalidRepoSpecAnswers422WithItsLines(t *testing.T) {
	h, specs := specRig("mia", true)
	w := put(h, "0", "bad\n")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "bad line") || len(specs.versions) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if c := call(h, http.MethodPost, specPath+"/check", url.Values{"base": {"0"}, "text": {"bad\n"}}); c.Code != 200 || !strings.Contains(c.Body.String(), "bad line") {
		t.Fatalf("check: %d %s", c.Code, c.Body)
	}
}

func TestOnlyAPersonWithPushSavesARepoSpec(t *testing.T) {
	readOnly, specs := specRig("ann", false)
	if w := put(readOnly, "0", "setup: a\n"); w.Code != http.StatusForbidden || len(specs.versions) != 0 {
		t.Fatalf("read only: %d %s", w.Code, w.Body)
	}
	if w := call(readOnly, http.MethodGet, specPath, nil); w.Code != 200 {
		t.Fatalf("a read-only person reads it: %d", w.Code)
	}
	token, specs := specRig(domain.ServicePerson("ci"), true)
	if w := put(token, "0", "setup: a\n"); w.Code != http.StatusForbidden || len(specs.versions) != 0 {
		t.Fatalf("service token: %d %s", w.Code, w.Body)
	}
	if w := call(token, http.MethodGet, specPath, nil); w.Code != 200 {
		t.Fatalf("a service token reads it: %d", w.Code)
	}
}

func TestARepositoryOutsideAPersonsReachHasNoSpecPage(t *testing.T) {
	h, _ := specRig("mia", true)
	if w := call(h, http.MethodGet, "/api/repositories/github.com/other/repo/spec", nil); w.Code != http.StatusNotFound {
		t.Fatalf("%d", w.Code)
	}
}

func TestARepositoryRowLinksItsSpecEditorInPlaceOfTheHomeSetupFile(t *testing.T) {
	row := repoRowOf(domain.RepositoryInfo{Repo: specRepo}, time.Now())
	if row.EditHref != "/repositories/github.com/oursky/shop/spec" {
		t.Fatalf("edit link %q", row.EditHref)
	}
}

func TestTheLockOfATaskListsItsRepoSpec(t *testing.T) {
	has := func(l domain.Lock) string {
		for _, f := range lockFields(l) {
			if f[0] == "repository settings" {
				return f[1]
			}
		}
		return "missing"
	}
	if got := has(domain.Lock{RepoSpec: "v2 sha256:ab"}); got != "v2 sha256:ab" {
		t.Fatalf("%q", got)
	}
	if got := has(domain.Lock{}); got != "none" {
		t.Fatalf("a lock with no repo spec shows %q", got)
	}
}

func TestTheLockOfATaskSaysWhyItsHomeMayNotBeTheNewest(t *testing.T) {
	l := domain.Lock{Home: "9d8c7b6a5f4e", Unknown: map[string]string{"home": "its newest commit could not be read"}}
	for _, f := range lockFields(l) {
		if f[0] == "home" && f[1] != "9d8c7b6, its newest commit could not be read" {
			t.Errorf("the home reads %q", f[1])
		}
	}
}

const secretPath = specPath + "/secrets/quay"

const quayValue = "quay-robot-password-9f1c"

func TestAPersonWithoutPushOrAServiceTokenSetsNoRepoSecret(t *testing.T) {
	for name, rig := range map[string]func() (http.Handler, *memSpecs){
		"read only":     func() (http.Handler, *memSpecs) { return specRig("ann", false) },
		"service token": func() (http.Handler, *memSpecs) { return specRig(domain.ServicePerson("ci"), true) },
	} {
		h, specs := rig()
		if w := call(h, http.MethodPut, secretPath, url.Values{"value": {quayValue}}); w.Code != http.StatusForbidden || len(specs.values) != 0 {
			t.Errorf("%s set a secret: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestAPersonWithPushSetsARepoSecretAndTheValueNeverComesBack(t *testing.T) {
	const value = quayValue
	h, specs := specRig("mia", true)
	w := call(h, http.MethodPut, secretPath, url.Values{"value": {value}})
	if w.Code != http.StatusOK || specs.values["quay"] != value || strings.Contains(w.Body.String(), value) {
		t.Fatalf("set: %d %s, stored %q", w.Code, w.Body, specs.values["quay"])
	}
	got := call(h, http.MethodGet, specPath, nil).Body.String()
	if !strings.Contains(got, `"name":"quay","set":true`) || strings.Contains(got, value) {
		t.Fatalf("the spec after the set: %s", got)
	}
	if w := call(h, http.MethodDelete, secretPath, nil); w.Code != http.StatusOK || len(specs.values) != 0 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodDelete, secretPath, nil); w.Code != http.StatusNotFound {
		t.Fatalf("removing a secret with no value: %d %s", w.Code, w.Body)
	}
	if w := call(h, http.MethodPut, secretPath, url.Values{"value": {""}}); w.Code != http.StatusBadRequest {
		t.Fatalf("an empty value: %d %s", w.Code, w.Body)
	}
}

func TestTheLockOfATaskListsTheHostsItsSpecGranted(t *testing.T) {
	hosts := func(l domain.Lock) string {
		for _, f := range lockFields(l) {
			if f[0] == "hosts" {
				return f[1]
			}
		}
		return "missing"
	}
	if got := hosts(domain.Lock{Hosts: []string{"api.osv.dev: GET|HEAD /**", "api.github.com: GET /advisories/**"}}); got != "api.osv.dev: GET|HEAD /**; api.github.com: GET /advisories/**" {
		t.Fatalf("%q", got)
	}
	if got := hosts(domain.Lock{}); got != "none" {
		t.Fatalf("a lock with no hosts shows %q", got)
	}
}
