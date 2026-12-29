package web

import (
	"context"
	gohtml "html"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func renderScreenPane(t *testing.T, v runView) string {
	t.Helper()
	v.Row.ID = "9"
	var html strings.Builder
	if err := screenPane(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	return html.String()
}

func TestTheScreenTabSaysOfEachBoxWhatTheBoxTabSaysAndFramesOnlyOneThatRuns(t *testing.T) {
	for name, c := range map[string]struct {
		v    runView
		says string
	}{
		"not started":  {runView{NotStarted: true}, "Not connected: the Box has not started yet."},
		"no Box yet":   {runView{}, "The agent has not started a Box yet."},
		"closed":       {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxStopped}}}, "Box main closed."},
		"failed":       {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxFailed, Detail: "setup exited 2."}}}, "Box main failed to start: setup exited 2."},
		"starting":     {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxStarting}}}, "Box main is starting."},
		"running":      {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}}, screenWatching},
		"unknown asks": {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}, AskedBox: "nope"}, "This task has no Box nope."},
	} {
		html := renderScreenPane(t, c.v)
		if !strings.Contains(html, `id="screensays" hx-preserve="true">`+gohtml.EscapeString(c.says)+"<") {
			t.Errorf("%s: the strip does not say %q:\n%s", name, c.says, html)
		}
		runs := name == "running"
		if got := strings.Contains(html, `data-runs="true" data-why="`+gohtml.EscapeString(screenWatching)+`">`); got != runs {
			t.Errorf("%s: a shown body runs %v, want %v:\n%s", name, got, runs, html)
		}
		if strings.Contains(html, "<iframe") {
			t.Errorf("%s: the page draws a frame itself, before the tab shows:\n%s", name, html)
		}
	}
}

func TestTheScreenTabOfSeveralBoxesHasTheBoxStripWithMainPickedFirst(t *testing.T) {
	html := renderScreenPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: "api", State: domain.BoxReady}, {Name: domain.MainBox, State: domain.BoxReady}, {Name: "db", State: domain.BoxStopped}}})
	for _, want := range []string{
		`aria-label="Boxes"`, `href="/tasks/9/screen?box=api"`, `href="/tasks/9/screen?box=db"`,
		`data-box="main" data-state="ready" aria-current="page" aria-selected="true">Box main</a>`,
		`data-screen-body="api" data-runs="true"`, `data-screen-body="db" data-runs="false" data-why="Box db closed."`,
		`id="screen-main" hx-preserve="true"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the strip of three Boxes lacks %s:\n%s", want, html)
		}
	}
	one := renderScreenPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}})
	if !strings.Contains(one, `<span class="mo-term-title" data-state="ready">Box main</span>`) || strings.Contains(one, `aria-label="Boxes"`) {
		t.Errorf("one Box draws:\n%s", one)
	}
}

// Anyone who may see a task watches its screen, as the Agent tab observes for, while its containers are kept and it has
// a Box or is yet to start one.
func TestTheScreenTabShowsToAnyoneWhoMaySeeTheTaskWhileItHasAKeptBox(t *testing.T) {
	main := []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}
	for name, c := range map[string]struct {
		v    runView
		want bool
	}{
		"a steerer":             {runView{ShellBoxes: main}, true},
		"one who may not steer": {runView{ShellBoxes: main, Locked: "You may not change tasks on this repository."}, true},
		"not started":           {runView{NotStarted: true}, true},
		"a closed Box":          {runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxStopped}}}, true},
		"no Box started":        {runView{}, false},
		"containers removed":    {runView{ShellBoxes: main, ContainersGone: true}, false},
	} {
		tabs := c.v.tabs()
		if got := slices.Contains(tabs, partScreen); got != c.want {
			t.Errorf("%s: the tabs %v show Screen %v, want %v", name, tabs, got, c.want)
		}
		if c.want && slices.Index(tabs, partScreen) != slices.Index(tabs, partAgent)+1 {
			t.Errorf("%s: Screen does not follow Agent in %v", name, tabs)
		}
	}
	if to := (runView{ContainersGone: true}).missingTab(partScreen); to == "" || to == partScreen {
		t.Errorf("the Screen address of a task with no containers goes to %q", to)
	}
	if tabNames[partScreen] != "Screen" {
		t.Errorf("the tab reads %q", tabNames[partScreen])
	}
}
