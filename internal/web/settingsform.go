package web

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SettingsForms writes a Settings tab's rows onto the settings document, keeping the keys and comments the tab does
// not show.
type SettingsForms interface {
	General(text, agent string) (string, error)
	Network(text string, f domain.NetworkForm) (string, error)
}

// agents are the agents the desk image ships, the choices of the default agent.
var agents = []string{domain.DefaultHarness, "grok"}

// settingsFormView is a Settings tab drawn as rows: a view of the newest version of the settings document.
type settingsFormView struct {
	Tab, Href string
	// Lead says which version the rows show and who saved it.
	Lead   string
	Base   int
	Agents []formChoice
	// Tests and Cases say what experiments and held_out hold, which the rows show and the YAML view changes. Testing
	// marks Tests as the experiments themselves, set in the mono face.
	Tests, Cases string
	Testing      bool
	Branches     []formChoice
	Hosts        []ruleRow
	Conns        []formChoice
	Preset       presetRow
}

// ruleRow is a rule as the Network tab shows it: Key is the credential it uses, empty for none, and App marks the
// GitHub App's. Fixed is a rule the rows cannot show whole, changed as YAML only.
type ruleRow struct {
	ID, Name, Hosts, Key, Methods string
	App, Fixed                    bool
}

// presetRow is preset_hosts as one choice: all, none, or keep for the list the document names.
type presetRow struct {
	Choice, Keep, Words string
}

// methodChoices are the methods a new host may allow, as the form posts them; empty is every method.
var methodChoices = []formChoice{{Value: "GET", Label: "GET"}, {Value: "GET POST", Label: "GET POST"}, {Value: "", Label: "all methods"}}

// settingsFormOf is tab as rows of the version cur.
func (s *server) settingsFormOf(r *http.Request, tab string, cur domain.SettingsVersion) (settingsFormView, error) {
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return settingsFormView{}, err //nolint:wrapcheck // the service names what it read
	}
	v := settingsFormView{
		Tab: tab, Href: sectionHref(tab), Lead: s.docLead(r.Context(), cur), Base: cur.N,
		Tests: testsText(doc.Experiments), Testing: len(doc.Experiments) > 0, Cases: casesText(doc.HeldOut),
	}
	agent := cmp.Or(doc.Harness, domain.DefaultHarness)
	choices := agents
	if !slices.Contains(choices, agent) {
		choices = append(slices.Clone(agents), agent)
	}
	for _, a := range choices {
		v.Agents = append(v.Agents, formChoice{Value: a, Label: a, On: a == agent})
	}
	if tab != "network" {
		return v, nil
	}
	chips, err := s.deps.Settings.Secrets(r.Context())
	if err != nil {
		return settingsFormView{}, err //nolint:wrapcheck // the service names what it read
	}
	app, hasApp := doc.GitHubApp()
	for _, c := range connectionsOf(chips, app, hasApp) {
		v.Conns = append(v.Conns, formChoice{Value: c.ID, Label: c.Label})
	}
	for i, b := range doc.Protected() {
		v.Branches = append(v.Branches, formChoice{ID: "branch-" + strconv.Itoa(i), Value: string(b), Label: string(b), On: true})
	}
	for i, rule := range doc.Rules {
		v.Hosts = append(v.Hosts, ruleRowOf(i, rule, app.Name))
	}
	v.Preset = presetOf(doc.PresetHosts)
	return v, nil
}

func ruleRowOf(i int, rule domain.Rule, appName string) ruleRow {
	hosts := make([]string, len(rule.Hosts))
	for j, h := range rule.Hosts {
		hosts[j] = h.String()
	}
	row := ruleRow{ID: "rule-" + strconv.Itoa(i), Name: rule.Name, Hosts: strings.Join(hosts, ", "), Key: rule.Credential, Methods: "all methods", Fixed: !rule.IsRow()}
	if rule.Credential != "" && rule.Credential == appName {
		row.Key, row.App = "GitHub App", true
	}
	if ms := rule.Allow.Methods(); !rule.Allow.Any && len(ms) > 0 {
		texts := make([]string, len(ms))
		for j, m := range ms {
			texts[j] = string(m)
		}
		row.Methods = strings.Join(texts, " ")
	}
	return row
}

func presetOf(groups []domain.HostGroup) presetRow {
	all := domain.PresetGroups()
	names := func(gs []domain.HostGroup) []string {
		out := make([]string, len(gs))
		for i, g := range gs {
			out[i] = string(g)
		}
		return out
	}
	switch {
	case groups == nil:
		first := names(all[:min(3, len(all))])
		return presetRow{Choice: "all", Words: strings.Join(first, ", ") + " and " + strconv.Itoa(len(all)-len(first)) + " more groups"}
	case len(groups) == 0:
		return presetRow{Choice: "none", Words: "None. Tasks reach only the hosts above."}
	}
	return presetRow{Choice: "keep", Keep: strconv.Itoa(len(groups)) + " groups", Words: strings.Join(names(groups), ", ")}
}

func testsText(exps []domain.Experiment) string {
	if len(exps) == 0 {
		return "None running"
	}
	parts := make([]string, len(exps))
	for i, e := range exps {
		arms := make([]string, len(e.Arms))
		for j, a := range e.Arms {
			arms[j] = a.Value + " " + strconv.Itoa(a.Weight)
		}
		parts[i] = e.Name + ": " + strings.Join(arms, ", ")
	}
	return strings.Join(parts, "; ")
}

func casesText(h domain.HeldOut) string {
	var parts []string
	switch n := len(h.Cases); {
	case n == 1:
		parts = append(parts, "1 fixed case, "+h.Cases[0].Spec+" on "+h.Cases[0].Input)
	case n > 1:
		parts = append(parts, strconv.Itoa(n)+" fixed cases")
	}
	if h.Recent != nil && *h.Recent > 0 {
		parts = append(parts, "the "+strconv.Itoa(*h.Recent)+" most recent tasks")
	}
	if len(parts) == 0 {
		return "None"
	}
	return strings.Join(parts, " and ")
}

// settingsTab draws tab as rows. A link to the YAML view or to a version goes to its own section, and a document the
// rows cannot read, or a portal that has no rows, opens As YAML, which names the problems.
func (s *server) settingsTab(w http.ResponseWriter, r *http.Request, tab string) {
	q := r.URL.Query()
	switch {
	case q.Has("version"):
		http.Redirect(w, r, "/settings/history?version="+url.QueryEscape(q.Get("version")), http.StatusSeeOther)
		return
	case q.Get("view") == "yaml" || s.deps.SettingsForms == nil:
		http.Redirect(w, r, "/settings/yaml", http.StatusSeeOther)
		return
	}
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	if len(s.deps.Settings.Check(cur.Text)) > 0 {
		http.Redirect(w, r, "/settings/yaml", http.StatusSeeOther)
		return
	}
	v, err := s.settingsFormOf(r, tab, cur)
	if err != nil {
		serverError(w, r, err)
		return
	}
	p := s.pageData(r)
	p.Settings = cur.N
	render(w, r, http.StatusOK, settingsForm(p, v))
}

// settingsFormText is the newest version's text with the posted tab written onto it. It answers the request itself
// and gives false when it cannot.
func (s *server) settingsFormText(w http.ResponseWriter, r *http.Request, base int) (string, bool) {
	if s.deps.SettingsForms == nil {
		refusal(w, r, http.StatusBadRequest, "This portal saves Settings as YAML only.")
		return "", false
	}
	cur, err := s.deps.Settings.Current(r.Context())
	if err != nil {
		serverError(w, r, err)
		return "", false
	}
	if cur.N != base {
		staleSave(w, r, cur.N)
		return "", false
	}
	text, err := s.tabText(r, cur.Text)
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case err != nil:
		serverError(w, r, err)
	default:
		return text, true
	}
	return "", false
}

// tabText writes the posted tab onto text. A row that does not read comes back as an InvalidSettingsError.
func (s *server) tabText(r *http.Request, text string) (string, error) {
	switch r.PostForm.Get("form") {
	case "general":
		agent, err := domain.ParseHarness(r.PostForm.Get("harness"))
		if err != nil {
			return "", invalidRows([]domain.SettingsProblem{{Message: err.Error()}})
		}
		return s.deps.SettingsForms.General(text, agent) //nolint:wrapcheck // the adapter names the problems
	case "network":
		f, err := s.readNetworkForm(r)
		if err != nil {
			return "", err
		}
		return s.deps.SettingsForms.Network(text, f) //nolint:wrapcheck // the adapter names the problems
	}
	return "", invalidRows([]domain.SettingsProblem{{Message: "The form names no Settings tab."}})
}

func invalidRows(problems []domain.SettingsProblem) error {
	return &domain.InvalidSettingsError{Problems: problems}
}

// readNetworkForm reads the posted Network tab. A rule the rows show whose box was unticked is removed, and a rule they
// cannot show is never named.
func (s *server) readNetworkForm(r *http.Request) (domain.NetworkForm, error) {
	pf := r.PostForm
	branches, problems := readBranches(pf)
	add, hostProblems := readNewHost(pf)
	if problems = append(problems, hostProblems...); len(problems) > 0 {
		return domain.NetworkForm{}, invalidRows(problems)
	}
	f := domain.NetworkForm{Branches: branches, Add: add, Preset: map[string]domain.PresetChoice{"all": domain.PresetAll, "none": domain.PresetNone}[pf.Get("preset")]}
	doc, err := s.deps.Settings.Newest(r.Context())
	if err != nil {
		return f, err //nolint:wrapcheck // the service names what it read
	}
	for _, rule := range doc.Rules {
		if rule.IsRow() && !slices.Contains(pf["rule"], rule.Name) {
			f.Remove = append(f.Remove, rule.Name)
		}
	}
	return f, nil
}

// readBranches reads the ticked branch chips and the one typed to add, never nil, since no branch means none.
func readBranches(pf url.Values) ([]domain.BranchPattern, []domain.SettingsProblem) {
	texts := pf["branch"]
	if extra := strings.TrimSpace(pf.Get("newbranch")); extra != "" {
		texts = append(texts, extra)
	}
	out := []domain.BranchPattern{}
	var problems []domain.SettingsProblem
	for _, text := range texts {
		b, err := domain.ParseBranchPattern(text)
		if err != nil {
			problems = append(problems, domain.SettingsProblem{Message: err.Error()})
		}
		out = append(out, b)
	}
	return out, problems
}

// readNewHost reads the host typed into Add host, nil when none was typed.
func readNewHost(pf url.Values) (*domain.HostRule, []domain.SettingsProblem) {
	text := strings.TrimSpace(pf.Get("newhost"))
	if text == "" {
		return nil, nil
	}
	host, err := domain.ParseHostPort(text)
	if err != nil {
		return nil, []domain.SettingsProblem{{Message: err.Error()}}
	}
	add := &domain.HostRule{Host: host, Credential: pf.Get("newconn")}
	for _, m := range strings.Fields(pf.Get("newmeth")) {
		add.Methods = append(add.Methods, domain.Method(m))
	}
	return add, nil
}
