package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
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

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(line); len(r) > maxReason {
		return string(r[:maxReason]) + "…"
	}
	return line
}

func readyWords(u *domain.WarmRow, now time.Time) string {
	return fmt.Sprintf("Ready, built %s from %s at %s", ago(now, u.BuiltAt), u.Branch, u.Commit.Short())
}

func failedWords(f *domain.WarmRow, now time.Time) string {
	return fmt.Sprintf("Failed %s: %s", ago(now, f.Ended()), firstLine(f.Failure))
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d KB", max(n>>10, 1))
}

func buildTook(w *domain.WarmRow) string {
	if w.StartedAt.IsZero() || !w.EndedAt.After(w.StartedAt) {
		return ""
	}
	return lasted(w.StartedAt, w.EndedAt)
}

var preparingWords = map[domain.WarmPhase]string{
	domain.WarmPreparing: "Preparing: an agent runs the setup command",
	domain.WarmSaving:    "Setup worked, saving what it made",
	domain.WarmChecking:  "Saved, running setup again to check it",
}

// warmWords words a machine's state: what is under way, else the state tasks start from and any newer failure.
func warmWords(m domain.RepositoryMachine, now time.Time) (headline, detail string, group domain.StateGroup) {
	pick := m.Pick()
	if a := m.Active(); a != nil {
		headline, group = "Queued", domain.GroupQueued
		if a.Phase == domain.WarmBuilding {
			headline, group = "Building…", domain.GroupRunning
		}
		if words, ok := preparingWords[a.Phase]; ok {
			headline, group = words, domain.GroupRunning
		}
		if pick.Use != nil {
			detail = readyWords(pick.Use, now)
		}
		return headline, detail, group
	}
	switch {
	case pick.Use != nil && pick.Failed != nil:
		return readyWords(pick.Use, now), "A newer build failed " + ago(now, pick.Failed.Ended()) + ": " + firstLine(pick.Failed.Failure), domain.GroupDone
	case pick.Use != nil:
		return readyWords(pick.Use, now), "", domain.GroupDone
	case pick.Failed != nil:
		return failedWords(pick.Failed, now), "", domain.GroupFailed
	}
	return "None yet", "", statePending
}

func captionOf(w *domain.WarmRow, now time.Time) string {
	s := "Last build " + string(w.Phase) + " " + ago(now, w.Ended()) + " from " + w.Branch + " at " + w.Commit.Short()
	if d := buildTook(w); d != "" {
		s += ", took " + d
	}
	if w.ImageBytes > 0 {
		s += ", image " + sizeText(w.ImageBytes)
	}
	return s
}

func machineViewOfRepo(m domain.RepositoryMachine, now time.Time) repoMachineView {
	v := repoMachineView{Name: m.Name, Offline: m.State != domain.MachineLinked && m.State != domain.MachineDraining}
	v.Headline, v.Detail, v.Group = warmWords(m, now)
	if m.Mirror != nil {
		v.Mirror = domain.GitCacheLine(m.Mirror.Line(now))
	}
	if a := m.Active(); a != nil && a.Phase == domain.WarmBuilding && !a.StartedAt.IsZero() {
		v.Dur = lasted(a.StartedAt, now)
	}
	if a := cmp.Or(m.Active(), m.Last()); a != nil {
		v.Task = string(a.Task)
	}
	v.Kind, v.Line = glyphOfGroup(v.Group), machineLine(m)
	if row := shownBuild(m); row != nil {
		v.Branch, v.Sha, v.Took, v.Age = row.Branch, row.Commit.Short(), buildTook(row), shortAgo(now, cmp.Or(row.Ended(), row.QueuedAt))
		if row.ImageBytes > 0 {
			v.Image = sizeText(row.ImageBytes)
		}
	}
	if last := m.Last(); last != nil {
		v.Caption, v.Open = captionOf(last, now), last.Phase == domain.WarmFailed
		if v.Dur == "" {
			v.Dur = buildTook(last)
		}
		if last.Output != "" {
			v.Log = strings.Split(last.Output, "\n")
		}
	}
	return v
}

// shownBuild is the build a machine's row speaks of: the one under way, else the one tasks start from, else the
// newest failure.
func shownBuild(m domain.RepositoryMachine) *domain.WarmRow {
	pick := m.Pick()
	return cmp.Or(m.Active(), pick.Use, pick.Failed)
}

// glyphOfGroup is the state glyph of a machine's state group, empty for none yet.
func glyphOfGroup(g domain.StateGroup) string {
	switch g {
	case domain.GroupRunning:
		return "working"
	case domain.GroupQueued:
		return "queued"
	case domain.GroupDone:
		return "done"
	case domain.GroupFailed:
		return "failed"
	}
	return ""
}

// machineLine words a machine's state in a few words, the row's line; its build output says the rest.
func machineLine(m domain.RepositoryMachine) string {
	pick := m.Pick()
	switch a := m.Active(); {
	case a != nil && a.Phase == domain.WarmQueued:
		return "Queued"
	case a != nil && a.Phase == domain.WarmBuilding:
		return "Building"
	case a != nil:
		return preparingWords[a.Phase]
	case pick.Use != nil:
		return "Ready"
	case pick.Failed != nil:
		return "Failed: " + firstLine(pick.Failed.Failure)
	}
	return "None yet"
}

// boxOf sums a repository's machines up: one under way first, else how many are ready for tasks to start from, else
// a failure. A failure where another machine is ready does not stop tasks, so its row says so on the repository's page.
func boxOf(ms []repoMachineView) repoBoxView {
	ready, age := 0, ""
	for _, m := range ms {
		if m.Kind == "done" {
			ready++
			age = cmp.Or(age, m.Age)
		}
	}
	for _, kind := range []string{"working", "queued", "done", "failed"} {
		for _, m := range ms {
			switch {
			case m.Kind != kind:
			case kind == "done":
				return repoBoxView{Kind: kind, Line: "Ready on " + plural(ready, "machine"), Age: age}
			case kind == "failed":
				return repoBoxView{Kind: kind, Line: "Failed on " + m.Name + ": " + strings.TrimPrefix(m.Line, "Failed: "), Age: m.Age}
			default:
				return repoBoxView{Kind: kind, Line: strings.TrimSuffix(m.Line, "…") + " on " + m.Name, Age: m.Age}
			}
		}
	}
	return repoBoxView{Line: "None yet"}
}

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

type repoList struct {
	Rows      []repoRowView
	Installed int
	// HomeCommit is a commit of the team's home the repositories were read at, to link its repos folder.
	HomeCommit domain.Commit
}

// repoRows lists the added repositories, those with their own settings in moor or a folder in the team's home, and
// says how many the app is installed on. A repository its tasks alone used is not listed; it can be added.
// reposNote is the Repositories entry's count in the section list: how many added repositories show a failed Box.
func reposNote(rows []repoRowView) sectionNote {
	failed := 0
	for _, r := range rows {
		if r.Box.Kind == "failed" {
			failed++
		}
	}
	if failed == 0 {
		return sectionNote{}
	}
	return sectionNote{Text: strconv.Itoa(failed) + " failed", Bad: true}
}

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
		Installed: list.Installed, AppSlug: s.appSlug(r.Context()), InstallURL: installURL(s.appSlug(r.Context())), Addable: addable,
	}))
}

// repositoryInfo reads the repository the path names, or answers for it. The stamp is the whole list's, so the stream
// is the one every page of the screen opens.
func (s *server) repositoryInfo(w http.ResponseWriter, r *http.Request) (domain.RepositoryInfo, bool) {
	sight := sightOf(r.Context())
	if !sight.Sees(repoOf(r)) {
		s.notFound(w, r)
		return domain.RepositoryInfo{}, false
	}
	info, err := s.deps.Repositories.Repository(r.Context(), repoOf(r))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, r, err)
	default:
		return info, true
	}
	return domain.RepositoryInfo{}, false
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
	h := repoHead{Row: s.repoRowFor(r.Context(), info, counts.of(info.Repo)), Tab: tab}
	if s.deps.RepoSpecs != nil {
		chips, err := s.deps.RepoSpecs.Secrets(r.Context(), info.Repo)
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
		render(w, r, http.StatusOK, repositoryBody(s.repoRowFor(r.Context(), info, counts.of(info.Repo))))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repository": s.jsonRepositoryOf(info, counts.of(info.Repo), true)})
}

func (s *server) buildRepository(w http.ResponseWriter, r *http.Request) {
	repo := repoOf(r)
	if _, ok := s.repositoryInfo(w, r); !ok {
		return
	}
	if why := sightOf(r.Context()).StartRefusal(repo); why != "" {
		refusal(w, r, http.StatusForbidden, why)
		return
	}
	q, err := s.deps.Repositories.BuildNow(r.Context(), repo, personOf(r.Context()))
	switch {
	case err == nil:
		builtReply(w, r, q)
	case errors.Is(err, domain.ErrNoSetupLine):
		refusal(w, r, http.StatusConflict, string(repo.Path)+" has no setup command. Add one in this repository's settings first.")
	case errors.Is(err, domain.ErrNotAllowed):
		refusal(w, r, http.StatusConflict, notAllowed(repo.Path))
	case errors.Is(err, domain.ErrNoMachineAlive):
		refusal(w, r, http.StatusConflict, "No machine is online to build on.")
	default:
		serverError(w, r, err)
	}
}

func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func builtText(q domain.BuildQueued) string {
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
	render(w, r, http.StatusOK, toastResponse(builtText(q)))
}
