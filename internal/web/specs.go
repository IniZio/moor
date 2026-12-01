package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// SpecSource lists the task specs of the team's home.
type SpecSource interface {
	TaskSpecs(ctx context.Context) ([]domain.SpecFile, error)
}

// HomeFiles says where a file of the team's home is on its forge at a commit, and gives false when the home has no
// forge page, such as a folder.
type HomeFiles interface {
	FileURL(file string, commit domain.Commit) (string, bool)
}

// homeURL links a home file, or gives nothing without a commit, a forge page or a safe address.
func (s *server) homeURL(file string, commit domain.Commit) string {
	if s.deps.Home == nil || file == "" || commit == "" {
		return ""
	}
	u, ok := s.deps.Home.FileURL(file, commit)
	if !ok {
		return ""
	}
	return safeURL(u)
}

// specEntry is a task spec file as the screens show it. Name is empty when the file holds no spec, and
// Problem says why a file is not usable, whether it did not parse or names a repository Settings lacks.
type specEntry struct {
	File    string
	Name    string
	Spec    domain.TaskSpec
	Problem string
	// URL is the file on the home's forge at the commit it was read at, and is empty when there is none. Label is the
	// file as the forge names it, with its repository in front.
	URL   string
	Label string
	// Prompt and SelfCheck are the prompts the saved task sends, and Skills the home skills it calls.
	Prompt    string
	SelfCheck string
	Skills    []string
	// SkillURLs links each skill's file in the home, for the skills the forge can link.
	SkillURLs map[string]string
	// EditHref opens the file in the editor, and HistoryURL lists its commits on the forge.
	EditHref   string
	HistoryURL string
}

// keyOf picks the entry in the left list: the spec's name, or the file when the file holds no spec.
func (e specEntry) keyOf() string {
	if e.Name != "" {
		return e.Name
	}
	return e.File
}

func (s *server) specEntries(ctx context.Context, allowed []domain.Repo) ([]specEntry, error) {
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		return nil, fmt.Errorf("task specs: %w", err)
	}
	out := make([]specEntry, len(files))
	for i, f := range files {
		out[i] = specEntry{File: f.File, Name: string(f.Spec.Name), Spec: f.Spec, Problem: f.Problem, URL: s.homeURL(f.File, f.Commit)}
		if !f.Valid() {
			continue
		}
		out[i].Problem = specWarning(f.Spec, allowed)
		e := &out[i]
		e.Label = fileLabel(e.URL, f.File)
		e.Prompt, e.SelfCheck = strings.TrimRight(f.Spec.Prompt, "\n "), strings.TrimRight(f.Spec.ReviewPrompt, "\n ")
		e.Skills = skillsNamed(e.Prompt, e.SelfCheck)
		e.SkillURLs = map[string]string{}
		for _, name := range e.Skills {
			if u := s.homeURL("skills/"+name+"/SKILL.md", f.Commit); u != "" {
				e.SkillURLs[name] = u
			}
		}
		if e.URL != "" {
			e.EditHref = "/home/edit/" + escapePath(f.File)
			e.HistoryURL = strings.Replace(e.URL, "/blob/", "/commits/", 1)
		}
	}
	return out, nil
}

// specWarning says what in a spec that loaded keeps it from starting all it says: a repository Settings lacks, a
// pull request repository the spec's own list leaves out, or a schedule with no repositories to fire on.
func specWarning(spec domain.TaskSpec, allowed []domain.Repo) string {
	if missing := paths(domain.RepositoriesNotAllowed(spec, allowed)); len(missing) > 0 {
		return strings.Join(missing, ", ") + " is not a repository the app is installed on. An organisation owner can add it by installing the app there."
	}
	if missing := paths(domain.EventRepositoriesNotAllowed(spec, allowed)); len(missing) > 0 {
		return strings.Join(missing, ", ") + " is under pull_request but the app is not installed on it, so pull requests there start no task. An organisation owner can add it by installing the app there."
	}
	if pr := spec.On.PullRequest; pr != nil && len(spec.Repositories) > 0 {
		if left := paths(slices.DeleteFunc(slices.Clone(pr.Repositories), func(r domain.Repo) bool { return slices.Contains(spec.Repositories, r) })); len(left) > 0 {
			return strings.Join(left, ", ") + " is under pull_request but not under the spec's repositories, so pull requests there start no task."
		}
	}
	if len(spec.On.Schedule) > 0 && len(spec.Repositories) == 0 {
		return "The schedule starts no task: list the repositories it runs on under repositories in the spec."
	}
	return ""
}

func paths(repos []domain.Repo) []string {
	out := make([]string, len(repos))
	for i, r := range repos {
		out[i] = string(r.Path)
	}
	return out
}

// runRepos lists the repositories a Run on a repository offers: the spec's own that Settings allows, or every
// allowed one when the spec lists none.
func runRepos(spec domain.TaskSpec, allowed []domain.Repo) []domain.Repo {
	if len(spec.Repositories) == 0 {
		return allowed
	}
	var out []domain.Repo
	for _, r := range spec.Repositories {
		if slices.Contains(allowed, r) {
			out = append(out, r)
		}
	}
	return out
}

// skillPhrase is how a prompt names a skill it calls: "the evidence skill". The spec file has no field for it.
var skillPhrase = regexp.MustCompile(`\bthe ([A-Za-z0-9][A-Za-z0-9_-]*) skill\b`)

// skillsNamed lists the skills the prompts name, each once, in the order they first appear.
func skillsNamed(prompts ...string) []string {
	var names []string
	for _, p := range prompts {
		for _, m := range skillPhrase.FindAllStringSubmatch(p, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
	}
	return names
}

// fileLabel names a file as its forge page does, "owner/name/path", and falls back to the path in the home.
func fileLabel(pageURL, file string) string {
	u, err := url.Parse(pageURL)
	if err != nil || pageURL == "" {
		return file
	}
	repo, _, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/blob/")
	if !ok {
		return file
	}
	return repo + "/" + file
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// startsFact is the Starts line of a saved task's page. Every saved task can also be run by hand.
func startsFact(s domain.TaskSpec) string {
	when := startsWhen(s)
	if len(when) == 0 {
		return "Only by hand"
	}
	text := strings.Join(when, ", and ")
	return strings.ToUpper(text[:1]) + text[1:] + ", or by hand"
}

// startsWhen words each event that starts a spec, without a verb in front.
func startsWhen(s domain.TaskSpec) []string {
	var when []string
	if pr := s.On.PullRequest; pr != nil {
		when = append(when, "when a pull request is "+pullRequestVerbs(pr.Types)+" on "+repositoryScope(s))
	}
	if len(s.On.Schedule) > 0 {
		crons := make([]string, len(s.On.Schedule))
		for i, sc := range s.On.Schedule {
			crons[i] = sc.Cron
			if sc.Timezone != "" {
				crons[i] += " in " + sc.Timezone
			}
		}
		when = append(when, "on the schedule "+strings.Join(crons, " and ")+", one task per repository")
	}
	return when
}

// startsText says when a spec starts a task, read from its on.
func startsText(s domain.TaskSpec) string {
	when := startsWhen(s)
	switch {
	case len(when) == 0:
		return "Starts only when it is run by hand."
	case s.On.WorkflowDispatch != nil:
		return "Starts " + strings.Join(when, ", and ") + ". You can also start it by hand."
	}
	return "Starts " + strings.Join(when, ", and ") + "."
}

// repositoryScope names where a pull request starts the spec: the event's own repositories when it lists any.
func repositoryScope(s domain.TaskSpec) string {
	repos := s.Repositories
	if pr := s.On.PullRequest; pr != nil && len(pr.Repositories) > 0 {
		repos = pr.Repositories
	}
	if len(repos) == 0 {
		return "any repository the app is installed on"
	}
	return strings.Join(paths(repos), " or ")
}

// pullRequestVerbs words the activity types a spec listens to: opened, updated and closed.
func pullRequestVerbs(types []domain.PullRequestType) string {
	if len(types) == 0 {
		types = domain.DefaultPullRequestTypes
	}
	var verbs []string
	add := func(v string) {
		if !slices.Contains(verbs, v) {
			verbs = append(verbs, v)
		}
	}
	for _, t := range types {
		switch t {
		case domain.PROpened, domain.PRReopened, domain.PRReadyForReview:
			add("opened")
		case domain.PRSynchronize:
			add("updated")
		case domain.PRClosed:
			add("closed")
		}
	}
	return strings.Join(verbs, " or ")
}

// runLabel names what a Run asks for: a pull request link for a spec with a pull request event, otherwise a repository.
func runLabel(s domain.TaskSpec) string {
	if s.On.PullRequest != nil {
		return "Pull request link"
	}
	return "Repository"
}

func runPlaceholder(s domain.TaskSpec) string {
	if s.On.PullRequest != nil {
		return "https://github.com/example-org/shop-web/pull/91"
	}
	return "example-org/shop-web"
}

func runURL(e specEntry) string { return "/api/task-specs/" + url.PathEscape(e.Name) + "/run" }

type jsonSpec struct {
	File         string   `json:"file"`
	Name         string   `json:"name"`
	Starts       string   `json:"starts"`
	Manual       bool     `json:"manual"`
	Repositories []string `json:"repositories"`
	Problem      string   `json:"problem"`
}

func (s *server) taskSpecs(w http.ResponseWriter, r *http.Request) {
	entries, err := s.specEntries(r.Context(), s.deps.Repos.List(r.Context()).Repos)
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonSpec, len(entries))
	for i, e := range entries {
		out[i] = jsonSpec{File: e.File, Name: e.Name, Manual: e.Spec.On.WorkflowDispatch != nil, Repositories: []string{}, Problem: e.Problem}
		if e.Name != "" {
			out[i].Starts = startsText(e.Spec)
		}
		for _, repo := range e.Spec.Repositories {
			out[i].Repositories = append(out[i].Repositories, string(repo.Path))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"specs": out})
}
