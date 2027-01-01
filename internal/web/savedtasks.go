package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// savedRow is one saved task as the Saved tasks list shows it: one line. Starts says what starts it, Repos names its
// repositories short and Full in whole, Next when a schedule starts it next, and Last how its newest task came out, nil
// when it never ran. Run opens the saved task's page with its Run menu open.
type savedRow struct {
	Name, Href, Version, Repos, Full, Next, Problem, Run string
	// Broken is a file that holds no saved task: Problem is its whole row. Otherwise Problem is a warning about the
	// saved task's repositories, drawn on the Runs on cell.
	Broken bool
	// Paused says Next is "Paused": no schedule or pull request starts it.
	Paused bool
	Starts startsView
	Last   *lastRun
	// Watch is who watches the saved task, empty for a file that holds none.
	Watch watchCell
}

type savedTasksView struct {
	Page page
	Rows []savedRow
	// NoInstall says the app is installed on no repository at all, which the page says once above the rows.
	NoInstall bool
	// Ran is how many saved tasks ran in the last day.
	Ran int
	// CanNew says the page offers New saved task, which needs the editor it leads to. New is that control as it is drawn.
	CanNew bool
	New    newTaskForm
	// Watching says the list shows who watches each saved task, which takes a Notify.
	Watching bool
	// Stamp is the state of the task table the list was read from, which the stream tells changes against. It is empty
	// without tasks.
	Stamp string
}

// newTaskForm is the New saved task control: open with the name typed and what is wrong with it after a refusal.
type newTaskForm struct {
	Open          bool
	Name, Problem string
}

const msgNoName = "Give it a name with at least one letter (a to z) or digit."

// cleanName is a name as typed with its spaces made single and trimmed.
func cleanName(typed string) string { return strings.Join(strings.Fields(typed), " ") }

// nameSlug is the saved task's own name for a name a person typed: lowercase, every run of anything but a to z and
// 0 to 9 becomes one dash, and no dash begins or ends it. It is empty for a name with no letter or digit.
func nameSlug(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < '0' || c > '9')
	})
	return strings.Join(words, "-")
}

// newTaskEditor is where the editor of the saved task a name makes is, or the control drawn again with why that name
// makes none: it gives no letter or digit, or a saved task already has it.
func (s *server) newTaskEditor(ctx context.Context, typed string) (string, newTaskForm, error) {
	name := cleanName(typed)
	form := newTaskForm{Open: true, Name: name}
	slug := nameSlug(name)
	file, err := domain.SavedSpecFile(slug)
	if err != nil {
		form.Problem = msgNoName
		return "", form, nil
	}
	cur, err := s.deps.TaskSpecs.Current(ctx, file)
	switch {
	case err != nil:
		return "", form, fmt.Errorf("saved task %s: %w", slug, err)
	case cur.N > 0:
		form.Problem = takenText(slug)
		return "", form, nil
	}
	return savedTaskURL(slug) + "?name=" + url.QueryEscape(name), form, nil
}

func (s *server) savedTasksView(r *http.Request) (savedTasksView, error) {
	ctx := r.Context()
	seen := s.repoMenuOf(ctx).Seen
	entries, err := s.specEntries(ctx, seen)
	if err != nil {
		return savedTasksView{}, err
	}
	v := savedTasksView{Page: s.pageData(r), Rows: make([]savedRow, len(entries)), CanNew: s.deps.TaskSpecs != nil, NoInstall: len(seen) == 0, Watching: s.deps.Notify != nil}
	if v.Stamp, err = s.taskStampOf(ctx); err != nil {
		return v, err
	}
	return v, s.fillSavedRows(ctx, &v, entries)
}

// fillSavedRows reads each saved task's watchers and last run into its row, and counts the runs of the last day.
func (s *server) fillSavedRows(ctx context.Context, v *savedTasksView, entries []specEntry) error {
	book, err := s.watchBookOf(ctx)
	if err != nil {
		return err
	}
	lasts, err := s.lastListings(ctx, len(entries))
	if err != nil {
		return err
	}
	now := s.now()
	for i, e := range entries {
		row := s.savedRowOf(e, v.NoInstall)
		l, ran := lasts[domain.SpecName(e.Name)]
		if ran && e.Name != "" {
			last, err := s.lastRunAt(ctx, l, now)
			if err != nil {
				return err
			}
			row.Last = &last
			v.Ran += btoi(now.Sub(l.Task.CreatedAt) < 24*time.Hour)
		}
		row.Watch = book.savedCell(e, row.Starts)
		v.Rows[i] = row
	}
	return nil
}

// savedRowOf is the row of a saved task, or of a file that holds none, before its last run.
func (s *server) savedRowOf(e specEntry, noInstall bool) savedRow {
	row := savedRow{Name: e.keyOf(), Href: savedPageHref(e.File), Next: e.Next, Problem: e.Problem, Broken: e.Name == "", Paused: e.Paused}
	if e.Version > 0 {
		row.Version = "v" + strconv.Itoa(e.Version)
	}
	if noInstall && e.Name != "" {
		row.Problem = otherWarning(e.Spec) // the page says the missing installation once
	}
	row.Run = row.Href + "?run=1"
	if e.Name != "" {
		row.Starts = s.startsShort(e.Spec)
	}
	row.Repos, row.Full = repoNames(e.Spec.Repositories)
	return row
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// lastRunAt is a saved task's newest task as its row shows it, with the question it waits on when it does.
func (s *server) lastRunAt(ctx context.Context, l domain.TaskListing, now time.Time) (lastRun, error) {
	ask := ""
	if l.Task.WaitsForPerson() && s.deps.Asks != nil {
		var err error
		if ask, err = s.openAskLine(ctx, l.Task.ID); err != nil {
			return lastRun{}, err
		}
	}
	return lastRunOf(l, ask, now), nil
}

// lastListings reads the newest task of every saved task in one query, by the saved task's name.
func (s *server) lastListings(ctx context.Context, n int) (map[domain.SpecName]domain.TaskListing, error) {
	if s.deps.Tasks == nil || n == 0 {
		return nil, nil
	}
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{LatestOfSpec: true, Limit: n, Sight: sightOf(ctx)})
	if err != nil {
		return nil, fmt.Errorf("newest task of each saved task: %w", err)
	}
	out := make(map[domain.SpecName]domain.TaskListing, len(list.Items))
	for _, l := range list.Items {
		if l.Task.Spec != nil {
			out[l.Task.Spec.Name] = l
		}
	}
	return out, nil
}

// savedPageHref is the page of the saved task kept at file: its runs, prompt and versions.
func savedPageHref(file string) string { return "/saved/" + savedSlug(file) }

// repoNames names repositories as the first one's short name and how many more there are, "shop-web +7", and by their
// whole paths.
func repoNames(repos []domain.Repo) (short, full string) {
	if len(repos) == 0 {
		return "any repository", "any repository"
	}
	short = path.Base(string(repos[0].Path))
	if len(repos) > 1 {
		short += " +" + strconv.Itoa(len(repos)-1)
	}
	return short, strings.Join(paths(repos), ", ")
}

func (s *server) openAskLine(ctx context.Context, id domain.TaskID) (string, error) {
	asks, err := s.deps.Asks.List(ctx, id)
	if err != nil {
		return "", fmt.Errorf("asks of %s: %w", id, err)
	}
	for _, a := range asks {
		if !a.Open() {
			continue
		}
		if a.Kind == domain.AskQuestion {
			head, _ := questionParts(a.Text)
			return head, nil
		}
		return domain.FirstLine(a.Text), nil
	}
	return "", nil
}

func (s *server) savedTasksPage(w http.ResponseWriter, r *http.Request) {
	status, form := http.StatusOK, newTaskForm{}
	if names, asked := r.URL.Query()["name"]; asked && s.deps.TaskSpecs != nil {
		to, refused, err := s.newTaskEditor(r.Context(), names[0])
		if err != nil {
			serverError(w, r, err)
			return
		}
		if to != "" {
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		status, form = http.StatusUnprocessableEntity, refused
	}
	v, err := s.savedTasksView(r)
	if err != nil {
		serverError(w, r, err)
		return
	}
	v.New = form
	render(w, r, status, savedTasksPage(v))
}

// startsKind mutes the Starts cell of a paused saved task.
func startsKind(paused bool) string {
	if paused {
		return "muted"
	}
	return "text"
}
