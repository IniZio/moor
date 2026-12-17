package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// recentScan is how many of the newest tasks Home looks through for result pages. The chips show the first few.
const recentScan = 20

// homeEach is the most saved tasks, and the most results, Home offers as chips.
const homeEach = 2

// nowEach is the most rows each of Home's two short lists shows.
const nowEach = 5

// homeView is what Home draws: the Tasks screen's reads (the repositories, the saved tasks and the newest tasks), the
// greeting's name, and the two lists of tasks to look at now. The top bar counts the lists' own rows.
type homeView struct {
	tasksView
	Hello string
	// Needs are the tasks the Tasks page draws with the needs glyph, Working the ones running, setting up or waiting
	// for a slot; both newest first and whole, where the page shows the first nowEach of each.
	Needs, Working []rowView
	Chips          []homeChip
	// Saved is how many saved tasks the Browse chip counts.
	Saved int
}

// homeChip is one shortcut under the box: a saved task to look at, or the result page of a recent task.
type homeChip struct {
	Label, Meta, Href string
	Result            bool
}

// firstName is the first word of the name the account menu shows.
func firstName(p page) string {
	if f := strings.Fields(p.Name); len(f) > 0 {
		return f[0]
	}
	return p.Person
}

// nowOf sorts the rows into what needs the person and what is working, each in the order the rows came in.
func nowOf(rows []rowView) (needs, working []rowView) {
	for _, r := range rows {
		switch r.glyph() {
		case "needs":
			needs = append(needs, r)
		case "working", "slot":
			working = append(working, r)
		}
	}
	return needs, working
}

// chipTitle is the name of a saved task, or its slug when the name is blank, so a chip always has a title.
func chipTitle(e specEntry) string {
	if n := strings.TrimSpace(e.Name); n != "" {
		return n
	}
	return savedSlug(e.File)
}

// repoBrief is the first repository a saved task lists by its short name and how many more it lists, so a chip's
// meta stays one short line however many repositories the task runs on.
func repoBrief(repos []domain.Repo) string {
	short, _ := repoNames(repos[:min(len(repos), 1)])
	if len(repos) > 1 {
		return short + " +" + strconv.Itoa(len(repos)-1)
	}
	return short
}

// homeChipsOf offers up to homeEach saved tasks and homeEach recent result pages, then Browse for the rest.
func homeChipsOf(specs []specEntry, rows []rowView) (chips []homeChip, saved int) {
	for _, e := range specs {
		if e.Problem != "" {
			continue
		}
		saved++
		if saved <= homeEach {
			chips = append(chips, homeChip{Label: chipTitle(e), Meta: "saved task · " + repoBrief(e.Spec.Repositories), Href: savedTaskHref(e.File)})
		}
	}
	results := 0
	for _, r := range rows {
		if r.Page > 0 && results < homeEach {
			results++
			chips = append(chips, homeChip{Label: r.Title, Meta: "result page · " + r.Age, Href: r.Href + "/" + partResult, Result: true})
		}
	}
	return chips, saved
}

func (s *server) homePage(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.Context(), url.Values{}, recentScan)
	if err != nil {
		serverError(w, r, err)
		return
	}
	t, err := s.tasksView(r, f)
	if err != nil {
		serverError(w, r, err)
		return
	}
	t.Repos = s.heroMenu(r.Context(), t.Repos)
	v := homeView{tasksView: t, Hello: firstName(t.Page)}
	v.Chips, v.Saved = homeChipsOf(t.Specs, t.List.Rows)
	v.Needs, v.Working = nowOf(t.List.Rows)
	// An Inbox that cannot be read shows no count, as the rail's own request does.
	if box, _, err := s.inbox(r.Context()); err == nil {
		n := len(box.Waiting)
		v.Page.Inbox = &n
	}
	render(w, r, http.StatusOK, homeScreen(v))
}

// needsText says how many tasks wait on the person, for the top bar.
func needsText(n int) string {
	if n == 1 {
		return "1 task needs you"
	}
	return strconv.Itoa(n) + " tasks need you"
}

// workingText says how many tasks are at work, for the top bar.
func workingText(n int) string { return strconv.Itoa(n) + " working" }

// nowShown is the rows a list shows, and how many more the Tasks page holds.
func nowShown(rows []rowView) (shown []rowView, more int) {
	shown = rows[:min(len(rows), nowEach)]
	return shown, len(rows) - len(shown)
}
