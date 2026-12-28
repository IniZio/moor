package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

type RepositoryService interface {
	Repositories(ctx context.Context) ([]domain.RepositoryInfo, error)
	Repository(ctx context.Context, repo domain.Repo) (domain.RepositoryInfo, error)
	BuildNow(ctx context.Context, repo domain.Repo, by domain.Person) (domain.BuildQueued, error)
}

const repositoriesChanged = "repositories-changed"

const (
	statePending = domain.StateGroup("pending")
	maxReason    = 160
)

type repoMachineView struct {
	// Kind is the glyph of the state the row shows, empty for none yet; Line words it in a few words.
	Kind, Line string
	// Branch, Sha, Took, Image and Age are the facts of the build the row shows, each empty when it has none.
	Branch, Sha, Took, Image, Age string
	Name                          string
	Offline                       bool
	Headline                      string
	Detail                        string
	Group                         domain.StateGroup
	Dur                           string
	Caption                       string
	Log                           []string
	Open                          bool
	// Mirror is the machine's git mirror line, empty when it has none.
	Mirror string
	// Task is the number of the Prepare task that makes the state shown, empty for a build.
	Task string
}

type repoRowView struct {
	ID         string
	Name       string
	Host       string
	Href       string
	APIPath    string
	Allowed    bool
	Setup      string
	HomeCommit string
	HomeError  string
	Skills     int
	// Tasks is how many tasks the repository had, and LiveTasks how many of them are still live.
	Tasks, LiveTasks int
	Machines         []repoMachineView
	// Box sums the machines up for the list: its glyph, line and age, as one row of the list shows the repository's Box.
	Box repoBoxView
	// Locked says why the person may not start tasks on a repository they can only read, and is empty when they may.
	Locked string
	// Can is what the person may do on the repository: "push", "read only", or "not installed" when the app is not on it.
	Can string
	// ForgeURL and EditHref link the repository and its spec editor.
	ForgeURL     string
	EditHref     string
	NotInstalled string
	// Prompts is what a prompt started here takes from the repository's settings, nil where that is not known.
	Prompts *domain.StartAccess
	// AppSlug is the GitHub App's public name on the pages of one repository, empty where it is not known.
	AppSlug string
}

// repoBoxView is the Box column of a repository's row: the state worth seeing first across its machines.
type repoBoxView struct {
	Kind, Line, Age string
}

type repositoriesView struct {
	Page  page
	Rows  []repoRowView
	Stamp string
	Note  string
	// Installed is how many repositories the app is installed on, of which Rows lists those the team has used.
	Installed int
	// AppSlug is the GitHub App's public name, empty while it is not known, and InstallURL the page that installs the
	// App on more repositories, empty with it.
	AppSlug, InstallURL string
	// Addable are the repositories the person may add, which the Add dialog offers.
	Addable []domain.Repo
}

type repositoryView struct {
	Page  page
	Head  repoHead
	Stamp string
}

func (s *server) repositoryRoutes(r chi.Router) {
	r.Get("/repositories", s.repositoriesPage)
	r.Get("/repositories/{host}/{owner}/{name}", s.repositoryPage)
	r.Get("/api/repositories", s.listRepositories)
	r.Get("/api/repositories/addable", s.addableRepositories)
	r.Get("/api/repositories/events", s.repositoryEvents)
	r.Get("/api/repositories/{host}/{owner}/{name}", s.getRepository)
	r.Post("/api/repositories/{host}/{owner}/{name}/build", s.buildRepository)
	s.repoMembershipRoutes(r)
	s.repoSpecRoutes(r)
	s.taskSpecRoutes(r)
}

func repoPath(r domain.Repo) string { return string(r.Host) + "/" + string(r.Path) }

func repoRowOf(info domain.RepositoryInfo, now time.Time) repoRowView {
	path := repoPath(info.Repo)
	v := repoRowView{
		ID: "repo-" + strings.NewReplacer("/", "-", ".", "-").Replace(strings.ToLower(path)), Name: string(info.Repo.Path), Host: string(info.Repo.Host),
		Href: "/repositories/" + path, APIPath: "/api/repositories/" + path, Allowed: info.Allowed, Setup: info.Setup,
		HomeCommit: info.HomeCommit.Short(), HomeError: info.HomeError, Skills: info.Skills,
		ForgeURL: "https://" + path, EditHref: "/repositories/" + path + "/spec",
	}
	if !info.Allowed {
		v.NotInstalled = notAllowed(info.Repo.Path)
	}
	for _, m := range info.Machines {
		v.Machines = append(v.Machines, machineViewOfRepo(m, now))
	}
	v.Box = boxOf(v.Machines)
	return v
}

func (s *server) seenRepositories(ctx context.Context) ([]domain.RepositoryInfo, error) {
	all, err := s.deps.Repositories.Repositories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	sight := sightOf(ctx)
	return slices.DeleteFunc(all, func(info domain.RepositoryInfo) bool { return !sight.Sees(info.Repo) }), nil
}

func repoKeyOf(r domain.Repo) string { return strings.ToLower(repoPath(r)) }

// taskCounts is how many tasks each repository had in the person's sight, by repository without case.
type taskCounts map[string]domain.RepoTaskCount

func (c taskCounts) of(r domain.Repo) domain.RepoTaskCount { return c[repoKeyOf(r)] }

func (s *server) taskCounts(ctx context.Context) (taskCounts, error) {
	out := taskCounts{}
	if s.deps.Tasks == nil {
		return out, nil
	}
	counts, err := s.deps.Tasks.TaskCounts(ctx, sightOf(ctx))
	if err != nil {
		return nil, fmt.Errorf("count tasks per repository: %w", err)
	}
	for _, c := range counts {
		sum := out[repoKeyOf(c.Repo)]
		sum.Repo, sum.Total, sum.Live = c.Repo, sum.Total+c.Total, sum.Live+c.Live
		out[repoKeyOf(c.Repo)] = sum
	}
	return out, nil
}

func (s *server) repoRowFor(ctx context.Context, info domain.RepositoryInfo, count domain.RepoTaskCount) repoRowView {
	v := repoRowOf(info, s.now())
	v.Tasks, v.LiveTasks = count.Total, count.Live
	v.Locked = sightOf(ctx).Refusal(info.Repo)
	switch {
	case !info.Allowed:
		v.Can = "not installed"
	case v.Locked != "":
		v.Can = "read only"
	default:
		v.Can = "push"
	}
	return v
}

// repoRowWithPrompts is the row of one repository with the access its prompts start with, for the pages and tools that
// show one repository.
func (s *server) repoRowWithPrompts(ctx context.Context, info domain.RepositoryInfo, count domain.RepoTaskCount) repoRowView {
	v := s.repoRowFor(ctx, info, count)
	if a, ok := s.promptAccess(ctx, info.Repo); ok {
		v.Prompts = &a
	}
	v.AppSlug = s.appSlug(ctx)
	return v
}

type repoList struct {
	Rows      []repoRowView
	Installed int
	// HomeCommit is a commit of the organisation's home the repositories were read at, to link its repos folder.
	HomeCommit domain.Commit
}

// repoRows lists the added repositories, those with their own settings in moor or a folder in the organisation's home, and
// says how many the app is installed on. A repository its tasks alone used is not listed; it can be added.
func (s *server) repoRows(ctx context.Context) (repoList, error) {
	all, err := s.seenRepositories(ctx)
	if err != nil {
		return repoList{}, err
	}
	counts, err := s.taskCounts(ctx)
	if err != nil {
		return repoList{}, err
	}
	var out repoList
	for _, info := range all {
		if info.Allowed {
			out.Installed++
		}
		out.HomeCommit = cmp.Or(out.HomeCommit, info.HomeCommit)
		if info.HasFolder {
			out.Rows = append(out.Rows, s.repoRowFor(ctx, info, counts.of(info.Repo)))
		}
	}
	return out, nil
}

func repoOf(r *http.Request) domain.Repo {
	return domain.Repo{Host: domain.RepoHost(chi.URLParam(r, "host")), Path: domain.RepoPath(chi.URLParam(r, "owner") + "/" + chi.URLParam(r, "name"))}
}

func (s *server) repositoriesPage(w http.ResponseWriter, r *http.Request) {
	list, err := s.repoRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	addable, err := s.addable(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, repositoriesScreen(repositoriesView{
		Page: s.settingsPageData(r), Rows: list.Rows, Stamp: stampOf(list.Rows), Note: s.repoMenu(r.Context()).Note,
		Installed: list.Installed, AppSlug: s.appSlug(r.Context()), InstallURL: domain.AppInstallURL(s.appSlug(r.Context())), Addable: addable,
	}))
}

// repositoryInfo reads the repository the path names, or answers for it. The stamp is the whole list's, so the stream
// is the one every page of the screen opens.
func (s *server) repositoryInfo(w http.ResponseWriter, r *http.Request) (domain.RepositoryInfo, bool) {
	info, err := s.readRepository(r.Context(), repoOf(r))
	switch {
	case errors.Is(err, errNotSeen):
		s.notFound(w, r)
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		return info, true
	}
	return domain.RepositoryInfo{}, false
}

// errNotSeen is a repository outside the sight of the person who asks.
var errNotSeen = errors.New("the repository is not in sight")

// readRepository reads repo for the sight in ctx, which is errNotSeen for a repository it does not see.
func (s *server) readRepository(ctx context.Context, repo domain.Repo) (domain.RepositoryInfo, error) {
	if !sightOf(ctx).Sees(repo) {
		return domain.RepositoryInfo{}, errNotSeen
	}
	info, err := s.deps.Repositories.Repository(ctx, repo)
	if err != nil {
		return info, fmt.Errorf("read %s: %w", repo.Path, err)
	}
	return info, nil
}

func (s *server) repositoryPage(w http.ResponseWriter, r *http.Request) {
	info, ok := s.repositoryInfo(w, r)
	if !ok {
		return
	}
	list, err := s.repoRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	head, err := s.repoHeadOf(r, info, "boxes")
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, repositoryScreen(repositoryView{Page: s.settingsPageData(r), Head: head, Stamp: stampOf(list.Rows)}))
}

// repoHeadOf is what each tab of one repository draws in its top bar.
func (s *server) repoHeadOf(r *http.Request, info domain.RepositoryInfo, tab string) (repoHead, error) {
	counts, err := s.taskCounts(r.Context())
	if err != nil {
		return repoHead{}, err
	}
	h := repoHead{Row: s.repoRowWithPrompts(r.Context(), info, counts.of(info.Repo)), Tab: tab}
	if s.deps.RepoSpecs != nil {
		chips, err := s.deps.RepoSpecs.Secrets(r.Context(), domain.RepoSettings(info.Repo))
		if err != nil {
			return repoHead{}, err //nolint:wrapcheck // the service names the repository
		}
		h.Keys = len(chips)
	}
	return h, nil
}

func (s *server) repositoryEvents(w http.ResponseWriter, r *http.Request) {
	sess, err := openStream(w, r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	stamp := func(ctx context.Context) (string, error) {
		list, err := s.repoRows(ctx)
		return stampOf(list.Rows), err
	}
	s.newFeed(sess, "repositories", r.URL.Query().Get("since"), ageEvery, stamp).run(r.Context(), "repository events")
}

func (s *server) listRepositories(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) {
		list, err := s.repoRows(r.Context())
		if err != nil {
			serverError(w, r, err)
			return
		}
		addable, err := s.addable(r.Context())
		if err != nil {
			serverError(w, r, err)
			return
		}
		render(w, r, http.StatusOK, repositoryRowsResponse(list.Rows, len(addable)))
		return
	}
	all, err := s.seenRepositories(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	counts, err := s.taskCounts(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonRepository, len(all))
	for i, info := range all {
		out[i] = s.jsonRepositoryOf(info, counts.of(info.Repo), false)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": out})
}

func (s *server) getRepository(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "HX-Request")
	info, ok := s.repositoryInfo(w, r)
	if !ok {
		return
	}
	counts, err := s.taskCounts(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	if isHTMX(r) {
		render(w, r, http.StatusOK, repositoryBody(s.repoRowWithPrompts(r.Context(), info, counts.of(info.Repo))))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repository": s.jsonRepositoryOf(info, counts.of(info.Repo), true)})
}

func (s *server) buildRepository(w http.ResponseWriter, r *http.Request) {
	repo := repoOf(r)
	if _, ok := s.repositoryInfo(w, r); !ok {
		return
	}
	q, why, status, err := s.queueBuild(r.Context(), repo)
	switch {
	case why != "":
		refusal(w, r, status, why)
	case err != nil:
		serverError(w, r, err)
	default:
		builtReply(w, r, q)
	}
}

// queueBuild has the person in ctx prepare repo on its machines, or says why not, with the status the API gives.
func (s *server) queueBuild(ctx context.Context, repo domain.Repo) (q domain.BuildQueued, why string, status int, err error) {
	return PrepareNow(ctx, s.deps.Repositories.BuildNow, repo, personOf(ctx), sightOf(ctx))
}

// PrepareNow has by, who sees with sight, prepare repo on its machines through build, or says why not, with the status the
// API gives. The Prepare now button, the repository_prepare tool and a thread's Apply of a setup line queue through it.
func PrepareNow(ctx context.Context, build func(context.Context, domain.Repo, domain.Person) (domain.BuildQueued, error), repo domain.Repo, by domain.Person, sight domain.Sight) (q domain.BuildQueued, why string, status int, err error) {
	if why := sight.StartRefusal(repo); why != "" {
		return q, why, http.StatusForbidden, nil
	}
	q, err = build(ctx, repo, by)
	if why := buildRefusal(repo, err); why != "" {
		return q, why, http.StatusConflict, nil
	}
	if err != nil {
		return q, "", 0, fmt.Errorf("prepare %s: %w", repo.Path, err)
	}
	return q, "", 0, nil
}

// buildRefusal words why BuildNow could not queue a build, empty for an error that is not a refusal.
func buildRefusal(repo domain.Repo, err error) string {
	switch {
	case errors.Is(err, domain.ErrNoSetupLine):
		return string(repo.Path) + " has no setup command. Add one in this repository's settings first."
	case errors.Is(err, domain.ErrNotAllowed):
		return notAllowed(repo.Path)
	case errors.Is(err, domain.ErrNoMachineAlive):
		return "No machine is online to build on."
	}
	return ""
}

func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// BuiltText is the sentence that says where a queued build runs.
func BuiltText(q domain.BuildQueued) string {
	var parts []string
	if len(q.Queued) > 0 {
		parts = append(parts, "Preparing on "+joinNames(q.Queued)+".")
	}
	if len(q.Busy) > 0 {
		parts = append(parts, "Already preparing on "+joinNames(q.Busy)+".")
	}
	if len(q.Waiting) > 0 {
		parts = append(parts, "Not queued on "+joinNames(q.Waiting)+" until its runner names its Box image.")
	}
	return strings.Join(parts, " ")
}

func builtReply(w http.ResponseWriter, r *http.Request, q domain.BuildQueued) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": append([]string{}, q.Queued...), "busy": append([]string{}, q.Busy...), "waiting": append([]string{}, q.Waiting...)})
		return
	}
	w.Header().Set("HX-Reswap", "none")
	w.Header().Set("HX-Trigger", repositoriesChanged)
	render(w, r, http.StatusOK, toastResponse(toastOK, BuiltText(q)))
}
