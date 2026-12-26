package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// SpecSource lists the saved task specs, with the notices about the organisation's home.
type SpecSource interface {
	TaskSpecs(ctx context.Context) ([]domain.SpecFile, error)
}

// Schedules words a schedule entry of a saved task and finds when it starts next, as the scheduler reads the entry. Words
// says false for an entry it has no words for.
type Schedules interface {
	Words(s domain.ScheduleOn) (string, bool)
	Next(s domain.ScheduleOn, after time.Time) (time.Time, bool)
}

// HomeFiles says where a file of the organisation's home is on its forge at a commit, and gives false when the home has no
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
	// Prompt and SelfCheck are the prompts the saved task sends.
	Prompt    string
	SelfCheck string
	// EditHref opens the saved task in its editor.
	EditHref string
	// Version is the saved version of the saved task, 0 for a file of the home.
	Version int
	// Starts says when the saved task starts, and Next when a schedule starts it next, empty with no schedule.
	Starts, Next string
	// Paused is set while a person has paused its automatic starts.
	Paused bool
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
		return nil, fmt.Errorf("saved tasks: %w", err)
	}
	out := make([]specEntry, len(files))
	for i, f := range files {
		out[i] = specEntry{File: f.File, Name: string(f.Spec.Name), Spec: f.Spec, Problem: f.Problem, Version: f.Version, Paused: f.Paused != nil}
		if !f.Valid() {
			continue
		}
		out[i].Problem = specWarning(f.Spec, allowed)
		e := &out[i]
		e.Prompt, e.SelfCheck = strings.TrimRight(f.Spec.Prompt, "\n "), strings.TrimRight(f.Spec.ReviewPrompt, "\n ")
		e.EditHref = savedTaskHref(f.File)
		e.Starts, e.Next = s.startsFact(f.Spec), s.nextStart(f.Spec)
	}
	return out, nil
}

// specWarning says what in a spec that loaded keeps it from starting all it says: a repository Settings lacks, a
// pull request repository the spec's own list leaves out, or a schedule with no repositories to fire on.
func specWarning(spec domain.TaskSpec, allowed []domain.Repo) string {
	if w := installWarning(spec, allowed); w != "" {
		return w
	}
	return otherWarning(spec)
}

// installWarning is the part of specWarning that the app's missing installation causes.
func installWarning(spec domain.TaskSpec, allowed []domain.Repo) string {
	if missing := paths(domain.RepositoriesNotAllowed(spec, allowed)); len(missing) > 0 {
		return strings.Join(missing, ", ") + " is not a repository the app is installed on. An organisation owner can add it by installing the app there."
	}
	if missing := paths(domain.EventRepositoriesNotAllowed(spec, allowed)); len(missing) > 0 {
		return strings.Join(missing, ", ") + " is under pull_request but the app is not installed on it, so pull requests there start no task. An organisation owner can add it by installing the app there."
	}
	return ""
}

// otherWarning is the part of specWarning that holds whatever the installation.
func otherWarning(spec domain.TaskSpec) string {
	if pr := spec.On.PullRequest; pr != nil && len(spec.Repositories) > 0 {
		if left := paths(slices.DeleteFunc(slices.Clone(pr.Repositories), func(r domain.Repo) bool { return slices.Contains(spec.Repositories, r) })); len(left) > 0 {
			return strings.Join(left, ", ") + " is under pull_request but not under the saved task's repositories, so pull requests there start no task."
		}
	}
	if len(spec.On.Schedule) > 0 && len(spec.Repositories) == 0 {
		return "The schedule starts no task: list the repositories it runs on under repositories in the saved task."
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
	for _, r := range oneEach(spec.Repositories) {
		if slices.Contains(allowed, r) {
			out = append(out, r)
		}
	}
	return out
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

// savedTaskHref is the page of the saved task kept in the portal's store at file.
func savedTaskHref(file string) string { return "/task-specs/" + savedSlug(file) }

// savedSlug is the slug of a saved task's file.
func savedSlug(file string) string {
	return strings.TrimSuffix(strings.TrimPrefix(file, domain.SavedSpecDir), ".yaml")
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// startsFact is the Starts line of a saved task's page. Every saved task can also be run by hand.
func (s *server) startsFact(spec domain.TaskSpec) string {
	when := s.startsWhen(spec)
	if len(when) == 0 {
		return "Only by hand"
	}
	text := strings.Join(when, ", and ")
	return strings.ToUpper(text[:1]) + text[1:] + ", or by hand"
}

// startsWhen words each event that starts a spec, without a verb in front.
func (s *server) startsWhen(spec domain.TaskSpec) []string {
	var when []string
	if pr := spec.On.PullRequest; pr != nil {
		when = append(when, "when a pull request is "+pullRequestVerbs(pr.Types)+" on "+repositoryScope(spec))
	}
	if len(spec.On.Schedule) > 0 {
		words := make([]string, len(spec.On.Schedule))
		for i, sc := range spec.On.Schedule {
			words[i] = s.scheduleWords(sc)
		}
		when = append(when, strings.Join(words, " and ")+", one task per repository")
	}
	return when
}

// scheduleWords says when one schedule entry starts a task, in lower case to follow a verb. An entry with no words
// keeps its cron as written, so the page never hides when a task starts.
func (s *server) scheduleWords(sc domain.ScheduleOn) string {
	if s.deps.Schedules != nil {
		if text, ok := s.deps.Schedules.Words(sc); ok {
			return strings.ToLower(text[:1]) + text[1:]
		}
	}
	text := "on the schedule " + sc.Cron
	if sc.Timezone != "" {
		text += " in " + sc.Timezone
	}
	return text
}

// nextStart is the earliest next start of a spec's schedules, written as the portal writes a time, and is empty for a
// spec that no schedule starts.
func (s *server) nextStart(spec domain.TaskSpec) string {
	if s.deps.Schedules == nil {
		return ""
	}
	now := s.now()
	var next time.Time
	var zone string
	for _, sc := range spec.On.Schedule {
		if at, ok := s.deps.Schedules.Next(sc, now); ok && (next.IsZero() || at.Before(next)) {
			next, zone = at, sc.Timezone
		}
	}
	if next.IsZero() {
		return ""
	}
	return nextText(next, zone)
}

// nextText writes a start as the Starts of a saved task is written, "Mon 21 Dec 09:00", in the schedule's own zone. The
// portal shows UTC, so the zone is named only for a schedule that keeps another, and a zone that cannot be loaded reads
// as UTC.
func nextText(at time.Time, zone string) string {
	loc := time.UTC
	if l, err := time.LoadLocation(zone); zone != "" && err == nil {
		loc = l
	}
	at = at.In(loc)
	text := at.Format("Mon 2 Jan 15:04")
	if name := at.Format("MST"); name != "UTC" {
		text += " " + name
	}
	return text
}

// startsText says when a spec starts a task, read from its on.
func (s *server) startsText(spec domain.TaskSpec) string {
	when := s.startsWhen(spec)
	switch {
	case len(when) == 0:
		return "Starts only when it is run by hand."
	case spec.On.WorkflowDispatch != nil:
		return "Starts " + strings.Join(when, ", and ") + ". You can also start it by hand."
	}
	return "Starts " + strings.Join(when, ", and ") + "."
}

// repositoryScope names where a pull request starts the spec: the event's own repositories when it lists any.
func repositoryScope(spec domain.TaskSpec) string {
	repos := spec.Repositories
	if pr := spec.On.PullRequest; pr != nil && len(pr.Repositories) > 0 {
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

// harnessHint is the launcher a Run uses when none is chosen: the spec's own, else the settings' default.
func harnessHint(s domain.TaskSpec) string {
	if s.Harness != "" {
		return s.Harness
	}
	return "default agent"
}

func runURL(e specEntry) string { return "/api/task-specs/" + url.PathEscape(e.Name) + "/run" }

type jsonSpec struct {
	File         string   `json:"file"`
	Name         string   `json:"name"`
	Starts       string   `json:"starts"`
	Next         string   `json:"next,omitempty"`
	Manual       bool     `json:"manual"`
	Repositories []string `json:"repositories"`
	Problem      string   `json:"problem"`
}

// listedSpecs is the saved tasks the list of saved tasks shows, in the page's order.
func (s *server) listedSpecs(ctx context.Context) ([]specEntry, error) {
	return s.specEntries(ctx, s.deps.Repos.List(ctx).Repos)
}

// runnable tells a saved task its page offers Run on: one that loaded, whatever else starts it.
func (e specEntry) runnable() bool { return e.Name != "" && e.EditHref != "" }

func (s *server) taskSpecs(w http.ResponseWriter, r *http.Request) {
	entries, err := s.listedSpecs(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonSpec, len(entries))
	for i, e := range entries {
		out[i] = jsonSpec{File: e.File, Name: e.Name, Manual: e.Spec.On.WorkflowDispatch != nil, Repositories: []string{}, Problem: e.Problem}
		if e.Name != "" {
			out[i].Starts, out[i].Next = s.startsText(e.Spec), e.Next
		}
		for _, repo := range e.Spec.Repositories {
			out[i].Repositories = append(out[i].Repositories, string(repo.Path))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"specs": out})
}
