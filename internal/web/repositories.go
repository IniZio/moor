package web

import (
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
	BuildNow(ctx context.Context, repo domain.Repo) (domain.BuildQueued, error)
}

const repositoriesChanged = "repositories-changed"

const (
	statePending = domain.StateGroup("pending")
	maxReason    = 160
)

type repoMachineView struct {
	Name     string
	Offline  bool
	Headline string
	Detail   string
	Group    domain.StateGroup
	Dur      string
	Caption  string
	Log      []string
	Open     bool
}

type repoRowView struct {
	ID         string
	Name       string
	Host       string
	Href       string
	APIPath    string
	Allowed    bool
	Setup      string
	SetupFile  string
	HomeCommit string
	HomeError  string
	Skills     int
	Machines   []repoMachineView
	// Locked stands where Build now would be, for a person who may read the repository but not push to it.
	Locked string
	// Can is what the person may do on the repository: "push" or "read only".
	Can string
}

type repositoriesView struct {
	Page  page
	Rows  []repoRowView
	Stamp string
	Note  string
}

type repositoryView struct {
	Page  page
	Row   repoRowView
	Stamp string
}

func (s *server) repositoryRoutes(r chi.Router) {
	r.Get("/repositories", s.repositoriesPage)
	r.Get("/repositories/{host}/{owner}/{name}", s.repositoryPage)
	r.Get("/api/repositories", s.listRepositories)
	r.Get("/api/repositories/events", s.repositoryEvents)
	r.Get("/api/repositories/{host}/{owner}/{name}", s.getRepository)
	r.Post("/api/repositories/{host}/{owner}/{name}/build", s.buildRepository)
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

// warmWords words a machine's state: what is under way, else the state tasks start from and any newer failure.
func warmWords(m domain.RepositoryMachine, now time.Time) (headline, detail string, group domain.StateGroup) {
	pick := m.Pick()
	if a := m.Active(); a != nil {
		headline, group = "Queued", domain.GroupQueued
		if a.Phase == domain.WarmBuilding {
			headline, group = "Building…", domain.GroupRunning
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
	if a := m.Active(); a != nil && a.Phase == domain.WarmBuilding && !a.StartedAt.IsZero() {
		v.Dur = lasted(a.StartedAt, now)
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

func repoRowOf(info domain.RepositoryInfo, now time.Time) repoRowView {
	path := repoPath(info.Repo)
	v := repoRowView{
		ID: "repo-" + strings.NewReplacer("/", "-", ".", "-").Replace(strings.ToLower(path)), Name: string(info.Repo.Path), Host: string(info.Repo.Host),
		Href: "/repositories/" + path, APIPath: "/api/repositories/" + path, Allowed: info.Allowed, Setup: info.Setup,
		SetupFile: "repos/" + path + "/setup", HomeCommit: info.HomeCommit.Short(), HomeError: info.HomeError, Skills: info.Skills,
	}
	for _, m := range info.Machines {
		v.Machines = append(v.Machines, machineViewOfRepo(m, now))
	}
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

func (s *server) repoRows(ctx context.Context) ([]repoRowView, error) {
	all, err := s.seenRepositories(ctx)
	if err != nil {
		return nil, err
	}
	now, sight := s.now(), sightOf(ctx)
	rows := make([]repoRowView, len(all))
	for i, info := range all {
		rows[i] = repoRowOf(info, now)
		rows[i].Locked = sight.Refusal(info.Repo)
	}
	return rows, nil
}

func repoOf(r *http.Request) domain.Repo {
	return domain.Repo{Host: domain.RepoHost(chi.URLParam(r, "host")), Path: domain.RepoPath(chi.URLParam(r, "owner") + "/" + chi.URLParam(r, "name"))}
}

func (s *server) repositoriesPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.repoRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	render(w, r, http.StatusOK, repositoriesScreen(repositoriesView{Page: s.pageData(r), Rows: rows, Stamp: stampOf(rows), Note: s.repoMenu(r.Context()).Note}))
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
	rows, err := s.repoRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	row := repoRowOf(info, s.now())
	row.Locked = sightOf(r.Context()).Refusal(info.Repo)
	render(w, r, http.StatusOK, repositoryScreen(repositoryView{Page: s.pageData(r), Row: row, Stamp: stampOf(rows)}))
}

func (s *server) repositoryEvents(w http.ResponseWriter, r *http.Request) {
	sess, err := openStream(w, r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	stamp := func(ctx context.Context) (string, error) {
		rows, err := s.repoRows(ctx)
		return stampOf(rows), err
	}
	s.newFeed(sess, "repositories", r.URL.Query().Get("since"), ageEvery, stamp).run(r.Context(), "repository events")
}

type jsonBuild struct {
	State      string     `json:"state"`
	Key        string     `json:"key"`
	Branch     string     `json:"branch"`
	Commit     string     `json:"commit"`
	HomeCommit string     `json:"home_commit"`
	QueuedAt   time.Time  `json:"queued_at"`
	StartedAt  *time.Time `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
	BuiltAt    *time.Time `json:"built_at"`
	Seconds    *int64     `json:"seconds"`
	ImageBytes int64      `json:"image_bytes"`
	Failure    string     `json:"failure"`
	Output     string     `json:"output,omitempty"`
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func jsonBuildOf(w *domain.WarmRow, withOutput bool) *jsonBuild {
	if w == nil {
		return nil
	}
	b := &jsonBuild{
		State: string(w.Phase), Key: w.Key, Branch: w.Branch, Commit: string(w.Commit), HomeCommit: string(w.HomeCommit), QueuedAt: w.QueuedAt,
		StartedAt: timeOrNil(w.StartedAt), EndedAt: timeOrNil(w.EndedAt), BuiltAt: timeOrNil(w.BuiltAt), ImageBytes: w.ImageBytes, Failure: w.Failure,
	}
	if !w.StartedAt.IsZero() && w.EndedAt.After(w.StartedAt) {
		n := int64(w.EndedAt.Sub(w.StartedAt).Seconds())
		b.Seconds = &n
	}
	if withOutput {
		b.Output = w.Output
	}
	return b
}

type jsonRepoMachine struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	State string     `json:"state"`
	Warm  string     `json:"warm"`
	Ready *jsonBuild `json:"ready"`
	Build *jsonBuild `json:"build"`
	Last  *jsonBuild `json:"last"`
}

type jsonRepository struct {
	Repository string            `json:"repository"`
	Host       string            `json:"host"`
	Path       string            `json:"path"`
	Allowed    bool              `json:"allowed"`
	Setup      string            `json:"setup"`
	SetupFile  string            `json:"setup_file"`
	HomeCommit string            `json:"home_commit"`
	HomeError  string            `json:"home_error"`
	Skills     int               `json:"skills"`
	Machines   []jsonRepoMachine `json:"machines"`
}

func (s *server) jsonRepositoryOf(info domain.RepositoryInfo, withOutput bool) jsonRepository {
	now := s.now()
	row := repoRowOf(info, now)
	out := jsonRepository{
		Repository: repoPath(info.Repo), Host: row.Host, Path: row.Name, Allowed: info.Allowed, Setup: info.Setup, SetupFile: row.SetupFile,
		HomeCommit: string(info.HomeCommit), HomeError: info.HomeError, Skills: info.Skills, Machines: []jsonRepoMachine{},
	}
	for i, m := range info.Machines {
		words := row.Machines[i].Headline
		if d := row.Machines[i].Detail; d != "" {
			words += ". " + d
		}
		out.Machines = append(out.Machines, jsonRepoMachine{
			ID: string(m.Machine), Name: m.Name, State: string(m.State), Warm: words,
			Ready: jsonBuildOf(m.Pick().Use, false), Build: jsonBuildOf(m.Active(), false), Last: jsonBuildOf(m.Last(), withOutput),
		})
	}
	return out
}

func (s *server) listRepositories(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) {
		rows, err := s.repoRows(r.Context())
		if err != nil {
			serverError(w, r, err)
			return
		}
		render(w, r, http.StatusOK, repositoryRows(rows))
		return
	}
	all, err := s.seenRepositories(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	out := make([]jsonRepository, len(all))
	for i, info := range all {
		out[i] = s.jsonRepositoryOf(info, false)
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": out})
}

func (s *server) getRepository(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "HX-Request")
	info, ok := s.repositoryInfo(w, r)
	if !ok {
		return
	}
	if isHTMX(r) {
		row := repoRowOf(info, s.now())
		row.Locked = sightOf(r.Context()).Refusal(info.Repo)
		render(w, r, http.StatusOK, repositoryBody(row))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repository": s.jsonRepositoryOf(info, true)})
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
	q, err := s.deps.Repositories.BuildNow(r.Context(), repo)
	switch {
	case err == nil:
		builtReply(w, r, repo, q)
	case errors.Is(err, domain.ErrNoSetupLine):
		refusal(w, r, http.StatusConflict, string(repo.Path)+" has no setup line. Add one in the team's home, in repos/"+repoPath(repo)+"/setup, first.")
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

func builtText(repo domain.Repo, q domain.BuildQueued) string {
	var parts []string
	if len(q.Queued) > 0 {
		parts = append(parts, "Build queued for "+string(repo.Path)+" on "+joinNames(q.Queued)+".")
	}
	if len(q.Busy) > 0 {
		parts = append(parts, "Already building on "+joinNames(q.Busy)+".")
	}
	if len(q.Waiting) > 0 {
		parts = append(parts, "Not queued on "+joinNames(q.Waiting)+" until its runner names its Box image.")
	}
	return strings.Join(parts, " ")
}

func builtReply(w http.ResponseWriter, r *http.Request, repo domain.Repo, q domain.BuildQueued) {
	if !isHTMX(r) {
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": append([]string{}, q.Queued...), "busy": append([]string{}, q.Busy...), "waiting": append([]string{}, q.Waiting...)})
		return
	}
	w.Header().Set("HX-Reswap", "none")
	w.Header().Set("HX-Trigger", repositoriesChanged)
	render(w, r, http.StatusOK, toastResponse(builtText(repo, q)))
}
