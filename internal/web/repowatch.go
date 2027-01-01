package web

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// The sentences the browser notifications switch shows when it cannot do what was asked. notify.js reads them from the
// data attributes of the switch.
const (
	pushUnsupported = "This browser cannot show notifications."
	pushDenied      = "The browser did not allow notifications."
	pushNotKept     = "moor did not keep the subscription."
	pushNotRemoved  = "moor did not remove the subscription."
)

// watchCell is who watches a repository or a saved task, and whether the viewer does: the Watched by cell and the
// switch beside it. Alone says a run there can start with no person, so a question it asks reaches only its watchers.
type watchCell struct {
	Scope, Label string
	// Watchers are the names of those who watch, the viewer as "You" first.
	Watchers []string
	On       bool
	Alone    bool
}

// nobody says nobody hears what a run that started by itself asks.
func (c watchCell) nobody() bool { return c.Alone && len(c.Watchers) == 0 }

func (c watchCell) watchedBy() string {
	if len(c.Watchers) == 0 {
		return "Nobody"
	}
	return strings.Join(c.Watchers, ", ")
}

func (c watchCell) pick() watchPick { return watchPick{Scope: c.Scope, Name: c.Label, On: c.On} }

// watchBook is every person's watches and the names to show them by.
type watchBook struct {
	all   map[domain.Person]domain.Watches
	me    domain.Person
	names personNames
}

// watchBookOf reads who watches what. Without a Notify nobody watches anything.
func (s *server) watchBookOf(ctx context.Context) (watchBook, error) {
	b := watchBook{me: personOf(ctx)}
	if s.deps.Notify == nil {
		return b, nil
	}
	all, err := s.deps.Notify.Watches(ctx)
	if err != nil {
		return b, err //nolint:wrapcheck // the store names it
	}
	b.all = all
	people := make([]domain.Person, 0, len(all))
	for p := range all {
		people = append(people, p)
	}
	b.names = s.namesOf(ctx, people...)
	return b, nil
}

// cell is who watches scope, labelled label in the toast of its switch.
func (b watchBook) cell(scope, label string, alone bool) watchCell {
	c := watchCell{Scope: scope, Label: label, Alone: alone, On: b.all[b.me][scope]}
	for p, w := range b.all {
		if w[scope] {
			c.Watchers = append(c.Watchers, cmp.Or(map[bool]string{true: "You"}[p == b.me], b.names.label(p)))
		}
	}
	slices.SortFunc(c.Watchers, func(x, y string) int {
		return cmp.Or(-cmp.Compare(btoi(x == "You"), btoi(y == "You")), strings.Compare(x, y))
	})
	return c
}

// startsAlone lists the saved tasks that start with no person: a pull request or a schedule, unless paused.
func (s *server) startsAlone(ctx context.Context) []domain.TaskSpec {
	if s.deps.Specs == nil {
		return nil
	}
	files, err := s.deps.Specs.TaskSpecs(ctx)
	if err != nil {
		return nil
	}
	var out []domain.TaskSpec
	for _, f := range files {
		if f.Valid() && f.Paused == nil && (f.Spec.On.PullRequest != nil || len(f.Spec.On.Schedule) > 0) {
			out = append(out, f.Spec)
		}
	}
	return out
}

// startsAloneOn says a saved task of specs can start a run on repo with no person.
func startsAloneOn(specs []domain.TaskSpec, repo domain.Repo) bool {
	return slices.ContainsFunc(specs, func(sp domain.TaskSpec) bool {
		return sp.StartsOnPullRequestsOf(repo) || (len(sp.On.Schedule) > 0 && slices.Contains(sp.Repositories, repo))
	})
}

// repoWatchRow is a repository on the Repositories page. Settings is where its own settings are, empty for a repository
// the App no longer reaches.
type repoWatchRow struct {
	Name, Settings, Tasks string
	Cell                  watchCell
}

type repoWatchView struct {
	Page   page
	Rows   []repoWatchRow
	Nobody int
	// Push says the browser may be offered notifications.
	Push bool
}

// listedRepo is a repository the page lists and where its own settings are, empty when the App no longer reaches it.
type listedRepo struct {
	Repo     domain.Repo
	Settings string
}

// reachedRepos are the added repositories and those tasks ran on that the organisation's settings or the App know, by key,
// each with a link to its settings.
func (s *server) reachedRepos(ctx context.Context, counts taskCounts) (map[string]listedRepo, error) {
	out := map[string]listedRepo{}
	if s.deps.Repositories == nil {
		return out, nil
	}
	seen, err := s.seenRepositories(ctx)
	if err != nil {
		return nil, err
	}
	for _, info := range seen {
		if info.HasFolder || counts.of(info.Repo).Total > 0 {
			out[repoKeyOf(info.Repo)] = listedRepo{Repo: info.Repo, Settings: "/repositories/" + repoPath(info.Repo) + "/spec"}
		}
	}
	return out, nil
}

// listedRepos are the repositories the page lists, by name: those the organisation added or tasks ran on.
func (s *server) listedRepos(ctx context.Context, counts taskCounts) ([]listedRepo, error) {
	byKey, err := s.reachedRepos(ctx, counts)
	if err != nil {
		return nil, err
	}
	for key, c := range counts {
		if _, ok := byKey[key]; !ok && c.Total > 0 {
			byKey[key] = listedRepo{Repo: c.Repo}
		}
	}
	out := slices.Collect(maps.Values(byKey))
	slices.SortFunc(out, func(a, b listedRepo) int {
		return strings.Compare(strings.ToLower(string(a.Repo.Path)), strings.ToLower(string(b.Repo.Path)))
	})
	return out, nil
}

func (s *server) repoWatchRows(ctx context.Context) ([]repoWatchRow, error) {
	book, err := s.watchBookOf(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.taskCounts(ctx)
	if err != nil {
		return nil, err
	}
	listed, err := s.listedRepos(ctx, counts)
	if err != nil {
		return nil, err
	}
	alone := s.startsAlone(ctx)
	rows := make([]repoWatchRow, len(listed))
	for i, l := range listed {
		rows[i] = repoWatchRow{
			Name: string(l.Repo.Path), Settings: l.Settings, Tasks: plural(counts.of(l.Repo).Total, "task"),
			Cell: book.cell(domain.RepoScope(l.Repo), string(l.Repo.Path), startsAloneOn(alone, l.Repo)),
		}
	}
	return rows, nil
}

func (s *server) repoWatchPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.repoWatchRows(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	v := repoWatchView{Page: s.pageData(r), Rows: rows, Push: s.deps.Push != nil}
	for _, row := range rows {
		v.Nobody += btoi(row.Cell.nobody())
	}
	render(w, r, http.StatusOK, repoWatchScreen(v))
}

// watchingRedirect sends the old Watching page to the Repositories page.
func watchingRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/repos", http.StatusMovedPermanently)
}

func repoWatchLead(v repoWatchView) string {
	if len(v.Rows) == 1 {
		return "1 repository"
	}
	return strconv.Itoa(len(v.Rows)) + " repositories"
}

// savedCell is who watches the saved task of e, whose row shows starts. A file that holds no saved task has none.
func (b watchBook) savedCell(e specEntry, starts startsView) watchCell {
	if e.Name == "" {
		return watchCell{}
	}
	alone := !e.Paused && (starts.Glyph == "pr" || starts.Glyph == "clock")
	return b.cell(domain.SpecScope(domain.SpecName(e.Name)), e.Name, alone)
}
