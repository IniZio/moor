package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// recentScan is how many of the newest tasks Home looks through for result pages. The chips show the first few.
const recentScan = 20

// homeEach is the most saved tasks, and the most results, Home offers as chips.
const homeEach = 2

// homeView is what Home draws: the Tasks screen's reads (the repositories, the saved tasks and the newest tasks), the
// greeting's name, and how many tasks wait on the person.
type homeView struct {
	tasksView
	Hello string
	Needs int
	Chips []homeChip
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

// homeChipsOf offers up to homeEach saved tasks and homeEach recent result pages, then Browse for the rest.
func homeChipsOf(specs []specEntry, rows []rowView) (chips []homeChip, saved int) {
	for _, e := range specs {
		if e.Problem != "" {
			continue
		}
		saved++
		if saved <= homeEach {
			short, _ := repoNames(e.Spec.Repositories)
			chips = append(chips, homeChip{Label: e.keyOf(), Meta: "saved task · " + short, Href: savedTaskHref(e.File)})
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
	t.Repos.Hero = true
	v := homeView{tasksView: t, Hello: firstName(t.Page)}
	v.Chips, v.Saved = homeChipsOf(t.Specs, t.List.Rows)
	// An Inbox that cannot be read shows no count, as the rail's own request does.
	if box, _, err := s.inbox(r.Context()); err == nil {
		n := len(box.Waiting)
		v.Page.Inbox = &n
		v.Needs = len(waitingTasks(box))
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
