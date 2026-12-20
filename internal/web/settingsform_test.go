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

func (*rowSettings) YourKeys(context.Context, domain.Person) ([]domain.OwnKey, error) {
	return nil, nil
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
	v := domain.SettingsVersion{N: cur.N + 1, Text: in.Text, SavedBy: in.By, Note: in.Note}
	s.vs = append(s.vs, v)
	return domain.SettingsSaved{Version: v}, nil
}

// History lists the versions newest first, each diff the whole text as added lines.
func (s *rowSettings) History(context.Context) ([]domain.SettingsEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.SettingsEntry, 0, len(s.vs))
	for i := len(s.vs) - 1; i >= 0; i-- {
		out = append(out, domain.SettingsEntry{SettingsVersion: s.vs[i], Diff: []domain.DiffLine{{Kind: domain.DiffAdded, Text: strings.TrimSpace(s.vs[i].Text)}}})
	}
	return out, nil
}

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

func TestGeneralShowsTheDefaultAgentAsARowInTheSettingsFrame(t *testing.T) {
	t.Parallel()
	recent := 2
	doc := domain.Settings{
		Harness:     "grok",
		Experiments: []domain.Experiment{{Name: "launcher", Field: "harness", Arms: []domain.Arm{{Value: "claude", Weight: 50}, {Value: "grok", Weight: 50}}}},
		HeldOut:     domain.HeldOut{Recent: &recent, Cases: []domain.HeldOutCase{{Spec: "Dependency check", Input: "example-org/shop-web"}}},
	}
	h, _, _ := rowRig(t, doc)
	body := call(h, http.MethodGet, "/settings", nil).Body.String()
	hasAll(t, body, `href="/settings" aria-current="page"><span class="os-sidebar-text">General</span>`, "Organisation settings · v1", "v1 · saved by", "Default agent",
		`<option value="grok" selected>grok</option>`, `<option value="claude">claude</option>`, "A/B tests", `href="/settings/yaml"`, "Open in YAML",
		"launcher: claude 50, grok 50", "1 fixed case, Dependency check on example-org/shop-web and the 2 most recent tasks", `name="form" value="general"`,
		`data-savebar hidden`, `name="note"`, "Save v2")
	if strings.Contains(body, "cm-host") {
		t.Fatalf("the General tab draws the YAML editor: %s", body)
	}
}

func TestTheOldYAMLAndVersionLinksOpenTheirSections(t *testing.T) {
	t.Parallel()
	h, _, _ := rowRig(t, domain.Settings{})
	for path, want := range map[string]string{
		"/settings?view=yaml":         "/settings/yaml",
		"/settings/network?view=yaml": "/settings/yaml",
		"/settings?version=4":         "/settings/history?version=4",
	} {
		w := call(h, http.MethodGet, path, nil)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
			t.Errorf("%s answered %d to %q, want %s", path, w.Code, w.Header().Get("Location"), want)
		}
	}
	yaml := call(h, http.MethodGet, "/settings/yaml", nil).Body.String()
	hasAll(t, yaml, "cm-host", "# Owned by the platform team.", `href="/settings/yaml" aria-current="page"`, `id="yamlsave"`, "Save v2", `name="note" form="yamlform"`)
	if strings.Contains(yaml, `id="yamlsave" type="submit" form="yamlform" class="os-button" data-variant="primary" data-size="sm" disabled`) {
		t.Fatalf("Save waits on a document with no problem: %s", yaml)
	}
}

func TestSavingGeneralWritesTheAgentAndTheNoteOntoTheNewestVersion(t *testing.T) {
	t.Parallel()
	h, set, forms := rowRig(t, domain.Settings{})
	w := rowPut(h, url.Values{"form": {"general"}, "base": {"1"}, "harness": {"grok"}, "note": {"switch to grok"}})
	hasAll(t, w.Body.String(), "Saved v2. Running tasks use it from now on.")
	if w.Header().Get("HX-Trigger") != "settings-saved" {
		t.Errorf("a save must tell the open section to draw itself again, HX-Trigger = %q", w.Header().Get("HX-Trigger"))
	}
	if forms.agent != "grok" || forms.onto != rowDoc || set.vs[1].Text != rowDoc+"harness: grok\n" || set.vs[1].Note != "switch to grok" {
		t.Fatalf("wrote %q onto %q, saved %+v", forms.agent, forms.onto, set.vs[1])
	}
	hasAll(t, rowPut(h, url.Values{"form": {"general"}, "base": {"2"}, "harness": {"claude"}}).Body.String(), "Saved v3.")
	hasAll(t, rowPut(h, url.Values{"form": {"general"}, "base": {"1"}, "harness": {"grok"}}).Body.String(), "Someone saved v3 while you were editing.")
	w = rowPut(h, url.Values{"form": {"general"}, "base": {"3"}, "harness": {"Not An Agent"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Fix the problem listed at the top of the form.") || len(set.vs) != 3 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestADocumentTheRowsCannotReadOpensAsYAMLWithTheProblemNamedAndSaveWaiting(t *testing.T) {
	t.Parallel()
	h, set, _ := rowRig(t, domain.Settings{})
	set.vs[0].Text = "a bad document"
	w := call(h, http.MethodGet, "/settings", nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings/yaml" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	body := call(h, http.MethodGet, "/settings/yaml", nil).Body.String()
	hasAll(t, body, "cm-host", `data-lines="2"`, "Line 2: harness must be text. Nothing is saved while a problem stands.",
		`class="mo-st-bad">1 problem</span>`, `data-size="sm" disabled>Save v2</button>`)
}

func TestACheckWhileEditingNamesTheProblemsAndHoldsSave(t *testing.T) {
	t.Parallel()
	h, _, _ := rowRig(t, domain.Settings{})
	check := func(text string) string {
		req := httptest.NewRequest(http.MethodPost, "/api/settings/check", strings.NewReader(url.Values{"base": {"1"}, "text": {text}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Body.String()
	}
	hasAll(t, check("a bad line"), `id="errs"`, `data-lines="2"`, "harness must be text.", `id="setlead"`, "v1 · editing", "1 problem",
		`id="yamlsave"`, `disabled hx-swap-oob="true">Save v2`)
	good := check("fine: yes")
	hasAll(t, good, `id="yamlsave"`, `hx-swap-oob="true">Save v2`)
	if strings.Contains(good, "disabled") || strings.Contains(good, "1 problem") || strings.Contains(good, "mo-st-problem\"") {
		t.Fatalf("a text with no problem holds Save: %s", good)
	}
}

func TestHistoryListsTheVersionsAndRestoreSavesAnOldTextAsANewVersion(t *testing.T) {
	t.Parallel()
	h, set, _ := rowRig(t, domain.Settings{})
	set.vs = append(set.vs, domain.SettingsVersion{N: 2, Text: "harness: grok\n", SavedBy: "ken", Note: "switch to grok"},
		domain.SettingsVersion{N: 3, Text: "harness: claude\n", SavedBy: "mia"})
	body := call(h, http.MethodGet, "/settings/history", nil).Body.String()
	hasAll(t, body, `href="/settings/history" aria-current="page"`, "Every save makes a version.", "v3", ">current<", "No note", "switch to grok", ">ken</span>",
		`aria-controls="diff-3"`, `id="diff-3" data-detail><td colspan="5">`, `id="diff-2" data-detail hidden`, `aria-label="Changes in v2"`,
		`form="restore-1"`, `id="restore-2"`, `name="base" value="3"`, `name="note" value="Restored v2"`, "harness: grok\n</textarea>")
	if strings.Contains(body, `id="restore-3"`) || strings.Contains(body, `id="diff-1"`) {
		t.Fatalf("the current version can be restored, or the first one compared: %s", body)
	}
	opened := call(h, http.MethodGet, "/settings/history?version=2", nil).Body.String()
	hasAll(t, opened, `id="diff-2" data-detail><td colspan="5">`, `id="diff-3" data-detail hidden`)
	w := rowPut(h, url.Values{"base": {"3"}, "text": {"harness: grok\n"}, "note": {"Restored v2"}})
	hasAll(t, w.Body.String(), "Saved v4.")
	if got := set.vs[3]; got.Text != "harness: grok\n" || got.Note != "Restored v2" || len(set.vs) != 4 {
		t.Fatalf("restored as %+v", got)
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
	hasAll(t, body, `href="/settings/network" aria-current="page"><span class="os-sidebar-text">Network</span>`, "Protected branches", `name="branch" value="release/**" checked`,
		`aria-label="Remove release/**"`, "Allowed hosts", `name="rule" value="npm" checked`, "registry.npmjs.org", "No key", ">GET<", "api.github.com",
		"<span>GitHub App</span>", "Open in YAML", "all methods", "Add host", "Read with no key", `<option value="all" selected>Every group</option>`,
		`name="form" value="network"`, `id="chiptpl"`)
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
	hasAll(t, w.Body.String(), "Saved v2.")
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
