package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// savedRow is one saved task as the Saved tasks page lists it. When says when it starts and next runs, Repos names
// its repositories short and Full in whole. Last is its newest task, nil when it never ran, and LastLine what came of it.
type savedRow struct {
	Name, Href, When, Repos, Full, Problem string
	Last                                   *rowView
	LastLine                               string
}

type savedTasksView struct {
	Page page
	Rows []savedRow
	// CanNew says the page offers New saved task, which needs the editor it leads to. New is that control as it is drawn.
	CanNew bool
	New    newTaskForm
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
	entries, err := s.specEntries(ctx, s.repoMenuOf(ctx).Seen)
	if err != nil {
		return savedTasksView{}, err
	}
	v := savedTasksView{Page: s.pageData(r), Rows: make([]savedRow, len(entries)), CanNew: s.deps.TaskSpecs != nil}
	for i, e := range entries {
		row := savedRow{Name: e.keyOf(), Href: savedTaskHref(e.File), When: e.Starts, Problem: e.Problem}
		if e.Next != "" {
			row.When += " · next " + e.Next
		}
		row.Repos, row.Full = repoNames(e.Spec.Repositories)
		if e.Name != "" {
			if row.Last, row.LastLine, err = s.lastTask(ctx, domain.SpecName(e.Name)); err != nil {
				return v, err
			}
		}
		v.Rows[i] = row
	}
	return v, nil
}

// lastTask is the newest task of a saved task and what came of it, nil when it never ran.
func (s *server) lastTask(ctx context.Context, name domain.SpecName) (*rowView, string, error) {
	list, err := s.deps.Tasks.ListTasks(ctx, domain.TaskFilter{Spec: name, Limit: 1, Sight: sightOf(ctx)})
	if err != nil {
		return nil, "", fmt.Errorf("last task of %s: %w", name, err)
	}
	if len(list.Items) == 0 {
		return nil, "", nil
	}
	row := rowOf(list.Items[0], s.now(), nil)
	line, err := s.lastLine(ctx, list.Items[0])
	return &row, line, err
}

// repoNames names repositories by their short names and by their whole paths.
func repoNames(repos []domain.Repo) (short, full string) {
	if len(repos) == 0 {
		return "any repository", "any repository"
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = path.Base(string(r.Path))
	}
	return strings.Join(names, ", "), strings.Join(paths(repos), ", ")
}

// lastLine is what came of a task in one line, as the Inbox and the run page read it: the question it waits on, the
// reason it failed, or the line of the newest result it published.
func (s *server) lastLine(ctx context.Context, it domain.TaskListing) (string, error) {
	t := it.Task
	switch {
	case t.State == domain.Waiting && s.deps.Asks != nil:
		return s.openAskLine(ctx, t.ID)
	case t.State.Group() == domain.GroupFailed:
		return domain.FirstLine(t.Failure), nil
	case it.Page > 0:
		return s.resultLine(ctx, t.ID)
	}
	return "", nil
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
