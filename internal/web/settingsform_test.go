package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// rowSettings keeps settings versions in memory: it refuses a text with "bad" in it and reads every text as doc.
type rowSettings struct {
	SettingsService
	mu  sync.Mutex
	vs  []domain.SettingsVersion
	doc domain.Settings
}

func (s *rowSettings) Current(context.Context) (domain.SettingsVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.vs) == 0 {
		return domain.SettingsVersion{}, nil
	}
	return s.vs[len(s.vs)-1], nil
}

func (s *rowSettings) Check(text string) []domain.SettingsProblem {
	if strings.Contains(text, "bad") {
		return []domain.SettingsProblem{{Line: 2, Message: "harness must be text"}}
	}
	return nil
}

func (s *rowSettings) Save(ctx context.Context, in domain.SettingsSave) (domain.SettingsSaved, error) {
	cur, _ := s.Current(ctx)
	switch {
	case in.Base != cur.N:
		return domain.SettingsSaved{}, &domain.StaleSettingsError{Newest: cur.N}
	case s.Check(in.Text) != nil:
		return domain.SettingsSaved{}, &domain.InvalidSettingsError{Problems: s.Check(in.Text)}
	case in.Text == cur.Text:
		return domain.SettingsSaved{Version: cur, Unchanged: true}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := domain.SettingsVersion{N: cur.N + 1, Text: in.Text, SavedBy: in.By}
	s.vs = append(s.vs, v)
	return domain.SettingsSaved{Version: v}, nil
}

func (s *rowSettings) History(context.Context) ([]domain.SettingsEntry, error) { return nil, nil }

func (s *rowSettings) Newest(context.Context) (domain.Settings, error) { return s.doc, nil }

func (s *rowSettings) Secrets(context.Context) ([]domain.SecretChip, error) { return nil, nil }

// rowForms stands in for the yamlfile adapter: it notes what it was given and writes a marker line onto the text.
type rowForms struct {
	mu    sync.Mutex
	agent string
	net   domain.NetworkForm
	onto  string
}

func (f *rowForms) General(text, agent string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agent, f.onto = agent, text
	return text + "harness: " + agent + "\n", nil
}

func (f *rowForms) Network(text string, form domain.NetworkForm) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.net, f.onto = form, text
	return text + "# network\n", nil
}

const rowDoc = "# Owned by the platform team.\n"

func rowRig(t *testing.T, doc domain.Settings) (http.Handler, *rowSettings, *rowForms) {
	t.Helper()
	set := &rowSettings{vs: []domain.SettingsVersion{{N: 1, Text: rowDoc}}, doc: doc}
	forms := &rowForms{}
	s := &server{deps: Deps{Settings: set, SettingsForms: forms}}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), personKey{}, domain.Person("mia"))))
		})
	})
	r.Get("/settings", s.settingsPage)
	r.Get("/settings/network", s.networkPage)
	s.settingsRoutes(r)
	return r, set, forms
}

func rowPut(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestGeneralShowsTheDefaultAgentAsARowWithEditAsYAMLOneLinkAway(t *testing.T) {
	t.Parallel()
	recent := 2
	doc := domain.Settings{
		Harness:     "grok",
		Experiments: []domain.Experiment{{Name: "launcher", Field: "harness", Arms: []domain.Arm{{Value: "claude", Weight: 50}, {Value: "grok", Weight: 50}}}},
		HeldOut:     domain.HeldOut{Recent: &recent, Cases: []domain.HeldOutCase{{Spec: "Dependency check", Input: "example-org/shop-web"}}},
	}
	h, _, _ := rowRig(t, doc)
	body := call(h, http.MethodGet, "/settings", nil).Body.String()
	hasAll(t, body, `href="/settings" aria-current>General</a>`, `href="/settings?view=yaml"`, "Edit as YAML", "Default agent",
		`<option value="grok" selected>grok</option>`, `<option value="claude">claude</option>`, `<details id="experiments"`, "A/B tests and Try cases",
		"launcher: claude 50, grok 50", "1 fixed case: Dependency check on example-org/shop-web, and the 2 most recent tasks", `name="form" value="general"`)
	if strings.Contains(body, "cm-host") || strings.Contains(body, "historybtn") {
		t.Fatalf("the General tab draws the YAML editor: %s", body)
	}
	yaml := call(h, http.MethodGet, "/settings?view=yaml", nil).Body.String()
	hasAll(t, yaml, "cm-host", "historybtn", "# Owned by the platform team.", `href="/settings"`, "Back to the form")
	if strings.Contains(yaml, `aria-label="Settings"`) {
		t.Fatalf("the YAML view draws the tabs: %s", yaml)
	}
}

func TestSavingGeneralWritesTheAgentOntoTheNewestVersion(t *testing.T) {
	t.Parallel()
	h, set, forms := rowRig(t, domain.Settings{})
	w := rowPut(h, url.Values{"form": {"general"}, "base": {"1"}, "harness": {"grok"}})
	hasAll(t, w.Body.String(), "Saved v2. Running tasks use it from now on.", `id="setform"`, `name="base" value="2"`)
	if forms.agent != "grok" || forms.onto != rowDoc || set.vs[1].Text != rowDoc+"harness: grok\n" {
		t.Fatalf("wrote %q onto %q, saved %q", forms.agent, forms.onto, set.vs[1].Text)
	}
	hasAll(t, rowPut(h, url.Values{"form": {"general"}, "base": {"2"}, "harness": {"claude"}}).Body.String(), "Saved v3.")
	hasAll(t, rowPut(h, url.Values{"form": {"general"}, "base": {"1"}, "harness": {"grok"}}).Body.String(), "Someone saved v3 while you were editing.")
	w = rowPut(h, url.Values{"form": {"general"}, "base": {"3"}, "harness": {"Not An Agent"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Fix the problem listed at the top of the form.") || len(set.vs) != 3 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestADocumentTheRowsCannotReadOpensAsYAMLAndSaysWhy(t *testing.T) {
	t.Parallel()
	h, set, _ := rowRig(t, domain.Settings{})
	set.vs[0].Text = "a bad document"
	body := call(h, http.MethodGet, "/settings", nil).Body.String()
	hasAll(t, body, "cm-host", "The form cannot read this document: fix the problems under the editor.")
	if strings.Contains(body, "Back to the form") {
		t.Fatalf("links a form that cannot read it: %s", body)
	}
}

func networkDoc(t *testing.T) domain.Settings {
	t.Helper()
	npm, err := domain.ParseHostPort("registry.npmjs.org")
	if err != nil {
		t.Fatal(err)
	}
	gh, err := domain.ParseHostPort("api.github.com")
	if err != nil {
		t.Fatal(err)
	}
	return domain.Settings{
		ProtectedBranches: []domain.BranchPattern{"main", "release/**"},
		Credentials:       []domain.Credential{{Name: "github", App: &domain.GitHubApp{AppID: 7}}},
		Rules: []domain.Rule{
			{Name: "npm", Hosts: []domain.HostPort{npm}, Allow: domain.Access{Entries: []domain.Entry{{Methods: []domain.Method{"GET"}, Path: "/**"}}}},
			{Name: "github-api", Hosts: []domain.HostPort{gh}, Credential: "github", Inject: domain.HeaderInject{Name: "Authorization", Form: "token {secret}"}, Allow: domain.Access{Any: true}},
		},
	}
}

func TestNetworkShowsBranchesHostsAndPresetAsRows(t *testing.T) {
	t.Parallel()
	h, _, _ := rowRig(t, networkDoc(t))
	body := call(h, http.MethodGet, "/settings/network", nil).Body.String()
	hasAll(t, body, `href="/settings/network" aria-current>Network</a>`, "Protected branches", `name="branch" value="release/**" checked`, "+ Add",
		"Allowed hosts", `name="rule" value="npm" checked`, "registry.npmjs.org", "No key", ">GET<", "api.github.com", "Uses GitHub. Edit as YAML to change.",
		"all methods", "Add host", "Package registries and toolchains", `<option value="all" selected>Every group</option>`, `name="form" value="network"`)
	if strings.Contains(body, `value="github-api"`) {
		t.Fatalf("a rule the rows cannot show can be removed: %s", body)
	}
}

func TestSavingNetworkReadsTheRowsIntoTheForm(t *testing.T) {
	t.Parallel()
	h, set, forms := rowRig(t, networkDoc(t))
	w := rowPut(h, url.Values{
		"form": {"network"}, "base": {"1"}, "branch": {"main"}, "newbranch": {"hotfix/**"}, "preset": {"none"},
		"newhost": {"api.example.com"}, "newconn": {"stripe"}, "newmeth": {"GET POST"},
	})
	hasAll(t, w.Body.String(), "Saved v2.", `href="/settings/network" aria-current>Network</a>`)
	f := forms.net
	if len(f.Branches) != 2 || f.Branches[1] != "hotfix/**" || f.Preset != domain.PresetNone || len(f.Remove) != 1 || f.Remove[0] != "npm" {
		t.Fatalf("read the form as %+v", f)
	}
	if f.Add == nil || f.Add.Host.String() != "api.example.com" || f.Add.Credential != "stripe" || len(f.Add.Methods) != 2 || set.vs[1].Text != rowDoc+"# network\n" {
		t.Fatalf("read the new host as %+v", f.Add)
	}
	w = rowPut(h, url.Values{"form": {"network"}, "base": {"2"}, "preset": {"all"}, "newhost": {"not a host"}})
	if w.Code != http.StatusUnprocessableEntity || len(set.vs) != 2 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
