package web

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SpecForms writes the saved task form onto a saved task's document, keeping the keys and comments the form does not
// show. Name names a document that has none.
type SpecForms interface {
	Apply(text, name string, f domain.SpecForm) (string, error)
}

// specFormView is the saved task form: rows that are a view of the saved task's document.
type specFormView struct {
	Doc           docView
	Title, Sub    string
	YAMLHref      string
	Form          domain.SpecForm
	PullWords     string
	ScheduleWords string
	Repos         []formChoice
	Access        []formChoice
	Hosts         []hostLine
	Try           specTryView
	// Run is the saved task's Run, with the menu its repositories are searched in; nil when it cannot be started by hand here.
	Run     *specEntry
	RunMenu repoMenu
	Watch   *watchPick
	// NewName is the name a person typed for a saved task that has no version yet, which its first save gives the document.
	NewName string
}

// formChoice is one ticked or unticked choice of the form, with the id its labels point at.
type formChoice struct {
	ID, Value, Label, Hint string
	On                     bool
}

// accessChoices are the GitHub access a saved task can give, in the order the form lists them.
var accessChoices = []formChoice{
	{Value: string(domain.ForgeRead), Label: "Read", Hint: "Clone and read the repository"},
	{Value: string(domain.ForgePush), Label: "Push", Hint: "Push branches it makes"},
	{Value: string(domain.ForgePullRequest), Label: "Open pull request", Hint: "Needs Push"},
	{Value: string(domain.ForgeComment), Label: "Comment", Hint: "On issues and pull requests"},
	{Value: string(domain.ForgeReview), Label: "Review", Hint: "Leave a pull request review"},
	{Value: string(domain.ForgeLabel), Label: "Label", Hint: "Add and remove labels"},
	{Value: string(domain.ForgeAlerts), Label: "Dependabot alerts", Hint: "Read the repository's alerts, where its App holds them"},
}

const yamlView = "?view=yaml"

// specFormOf is the form of the saved task's newest version, or why the form cannot show it.
func (s *server) specFormOf(r *http.Request, slug string, cur domain.SettingsVersion, doc docView, entries []domain.SettingsEntry) (specFormView, string) {
	spec, err := s.deps.TaskSpecs.Check(cur.Text)
	if cur.Text != "" && err != nil {
		return specFormView{}, "It does not read as a saved task: the problems are under the editor."
	}
	form, why := domain.FormOf(spec)
	if why != "" {
		return specFormView{}, why
	}
	v := specFormView{
		Doc: doc, Title: cmp.Or(string(spec.Name), slug), Sub: s.editedLine(r, entries), YAMLHref: "/task-specs/" + slug + yamlView,
		Form: form, PullWords: "When a pull request is " + pullRequestVerbs(nil) + ".", ScheduleWords: "On a timetable.",
	}
	if pr := spec.On.PullRequest; pr != nil {
		v.PullWords = "When a pull request is " + pullRequestVerbs(pr.Types) + "."
	}
	if form.Schedule != nil {
		words := s.scheduleWords(*form.Schedule)
		v.ScheduleWords = strings.ToUpper(words[:1]) + words[1:] + "."
	}
	v.Repos = s.repoChoices(r, form.Repositories)
	for _, c := range accessChoices {
		c.ID, c.On = "access-"+c.Value, slices.Contains(form.Access, domain.ForgeAction(c.Value))
		v.Access = append(v.Access, c)
	}
	for i, h := range spec.Hosts {
		host := h.Host.String()
		v.Hosts = append(v.Hosts, hostLine{ID: "host-" + strconv.Itoa(i), Field: "host", Value: host, Host: host, Methods: allowsText(h), EditHref: v.YAMLHref})
	}
	return v, ""
}

// formPage is the saved task form, and true when the page draws it: the YAML view was not asked for and the form can
// show the document. Otherwise it links the form from v, or says in v why the form cannot show the document.
func (s *server) formPage(r *http.Request, slug string, cur domain.SettingsVersion, v *docView, entries []domain.SettingsEntry) (specFormView, bool) {
	if s.deps.SpecForms == nil {
		return specFormView{}, false
	}
	form, why := s.specFormOf(r, slug, cur, *v, entries)
	if why == "" && r.URL.Query().Get("view") != "yaml" {
		return form, true
	}
	if v.Note = why; why == "" {
		v.Form = "/task-specs/" + slug
	}
	return form, false
}

// editedLine says who saved the newest version and when.
func (s *server) editedLine(r *http.Request, entries []domain.SettingsEntry) string {
	if len(entries) == 0 {
		return "Saved task · not saved yet"
	}
	e := entries[0]
	return "Saved task · edited by " + s.savers(r.Context(), entries[:1]).label(e.SavedBy) + " " + ago(s.now(), e.SavedAt)
}

// repoChoices are the saved task's repositories, ticked, then the other repositories Settings allows, to add.
func (s *server) repoChoices(r *http.Request, picked []domain.Repo) []formChoice {
	var out []formChoice
	add := func(repo domain.Repo, on bool) {
		out = append(out, formChoice{ID: "repo-" + strconv.Itoa(len(out)), Value: repo.String(), Label: repo.Name(), Hint: string(repo.Path), On: on})
	}
	for _, repo := range picked {
		add(repo, true)
	}
	for _, repo := range s.repoMenuOf(r.Context()).Repos {
		if !slices.Contains(picked, repo) {
			add(repo, false)
		}
	}
	return out
}

// allowsText is what a host row says it allows: GET for a host that only reads, else its requests.
func allowsText(h domain.HostAllow) string {
	if h.Alone() {
		return "GET"
	}
	out := make([]string, len(h.Allow))
	for i, e := range h.Allow {
		out[i] = strings.TrimSuffix(e.String(), " /**")
	}
	return strings.Join(out, ", ")
}

func scheduleCron(v specFormView) string {
	if v.Form.Schedule == nil {
		return ""
	}
	return v.Form.Schedule.Cron
}

func scheduleZone(v specFormView) string {
	if v.Form.Schedule == nil {
		return ""
	}
	return v.Form.Schedule.Timezone
}

// isFormSave says whether a save or a Try came from the form rather than the YAML editor.
func isFormSave(r *http.Request) bool { return r.PostForm.Get("form") != "" }

// formText is the text of version base of the saved task in file with the posted form written onto it. It answers the
// request itself and gives false when it cannot.
func (s *server) formText(w http.ResponseWriter, r *http.Request, slug, file string, base int) (string, bool) {
	if s.deps.SpecForms == nil {
		refusal(w, r, http.StatusBadRequest, "This portal saves a saved task as YAML only.")
		return "", false
	}
	form, problems := readSpecForm(r)
	if len(problems) > 0 {
		refused(w, r, problems)
		return "", false
	}
	text, err := s.deps.TaskSpecs.VersionText(r.Context(), file, base)
	if errors.Is(err, domain.ErrNotFound) {
		s.staleTaskSpec(w, r, file)
		return "", false
	}
	if err == nil {
		text, err = s.deps.SpecForms.Apply(text, cmp.Or(cleanName(r.PostForm.Get("name")), slug), form)
	}
	var invalid *domain.InvalidSettingsError
	switch {
	case errors.As(err, &invalid):
		refused(w, r, invalid.Problems)
	case err != nil:
		refused(w, r, []domain.SettingsProblem{{Message: err.Error()}})
	default:
		return text, true
	}
	return "", false
}

// readSpecForm reads the posted form, and gives a problem for each repository or host that does not read.
func readSpecForm(r *http.Request) (domain.SpecForm, []domain.SettingsProblem) {
	pf := r.PostForm
	on := pf["on"]
	f := domain.SpecForm{
		Prompt: strings.ReplaceAll(pf.Get("prompt"), "\r\n", "\n"),
		ByHand: slices.Contains(on, "hand"), PullRequest: slices.Contains(on, "pr"),
	}
	if slices.Contains(on, "schedule") {
		f.Schedule = &domain.ScheduleOn{Cron: strings.TrimSpace(pf.Get("cron")), Timezone: strings.TrimSpace(pf.Get("timezone"))}
	}
	var problems []domain.SettingsProblem
	for _, text := range pf["repo"] {
		repo, err := domain.ParseRepo(text)
		if err != nil {
			problems = append(problems, domain.SettingsProblem{Message: err.Error()})
		}
		f.Repositories = append(f.Repositories, repo)
	}
	for _, a := range pf["access"] {
		f.Access = append(f.Access, domain.ForgeAction(a))
	}
	hosts := pf["host"]
	if extra := strings.TrimSpace(pf.Get("newhost")); extra != "" {
		hosts = append(hosts, extra)
	}
	for _, text := range hosts {
		h, err := domain.ParseHostPort(text)
		if err != nil {
			problems = append(problems, domain.SettingsProblem{Message: err.Error()})
		}
		f.Hosts = append(f.Hosts, h)
	}
	return f, problems
}
