package web

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func renderBoxPane(t *testing.T, v runView) string {
	t.Helper()
	v.Row.ID = "9"
	var html strings.Builder
	if err := boxPane(v).Render(context.Background(), &html); err != nil {
		t.Fatal(err)
	}
	return html.String()
}

var paneBoxes = []domain.NamedBox{
	{Name: domain.MainBox, State: domain.BoxStopped},
	{Name: "api", State: domain.BoxReady},
	{Name: "web", State: domain.BoxStarting},
	{Name: "db", State: domain.BoxFailed, Detail: "setup exited 2."},
}

func TestTheBoxWellHasATabForEachBoxInItsStripAndShowsThePickedOneThatRuns(t *testing.T) {
	html := renderBoxPane(t, runView{ShellBoxes: paneBoxes})
	for _, want := range []string{
		`aria-label="Boxes"`, `data-state="ready" aria-current="page" aria-selected="true">Box api</a>`,
		`data-glyph="close"><use href="/static/os/icons.svg#close"></use></svg> Box main</a>`,
		`data-glyph="dots"><use href="/static/os/icons.svg#dots"></use></svg> Box web</a>`,
		`data-glyph="circle-x"><use href="/static/os/icons.svg#circle-x"></use></svg> Box db</a>`,
		`href="/tasks/9/box?box=web"`,
		`id="boxterm-api"`, `data-box-body="api" data-runs="true"`,
		"A shell of your own. It ends when you leave this page.",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("with main closed the well lacks %s:\n%s", want, html)
		}
	}
	if i := strings.Index(html, `aria-current="page"`); i < 0 || !strings.HasPrefix(html[strings.LastIndex(html[:i], "<a"):], `<a class="os-tabs-tab" href="/tasks/9/box?box=api"`) {
		t.Errorf("the running api is not the picked Box:\n%s", html)
	}
	if strings.Contains(html, "mo-box-pick") || strings.Contains(html, `data-variant="segmented"`) {
		t.Errorf("the Boxes sit in a row above the well, not in its strip:\n%s", html)
	}
	both := renderBoxPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: "api", State: domain.BoxReady}, {Name: domain.MainBox, State: domain.BoxReady}}})
	if !strings.Contains(both, `data-box-body="main" data-runs="true" data-why="A shell of your own. It ends when you leave this page.">`) {
		t.Errorf("with main running the well picks another:\n%s", both)
	}
}

func TestTheBoxWellOfOneBoxNamesItWithoutTabs(t *testing.T) {
	html := renderBoxPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}})
	if !strings.Contains(html, `<span class="mo-term-title" data-state="ready">Box main</span>`) || strings.Contains(html, `aria-label="Boxes"`) {
		t.Errorf("one Box draws:\n%s", html)
	}
}

func TestTheBoxWellSaysInOneSentenceWhyAPickedBoxThatDoesNotRunHasNoShell(t *testing.T) {
	for asked, says := range map[string]string{
		"main": ">Box main closed.<",
		"web":  ">Box web is starting.<",
		"db":   ">Box db failed to start: setup exited 2.<",
		"nope": ">This task has no Box nope.<",
	} {
		html := renderBoxPane(t, runView{ShellBoxes: paneBoxes, AskedBox: asked})
		if !strings.Contains(html, `id="boxsays">`+says[1:]) || strings.Contains(html, "boxline") {
			t.Errorf("picking %s the strip does not say %q:\n%s", asked, says, html)
		}
		if asked == "nope" && (strings.Contains(html, "aria-current") || strings.Contains(html, `data-runs="true" data-why="A shell of your own. It ends when you leave this page.">`)) {
			t.Errorf("an unknown Box picks one:\n%s", html)
		}
		if strings.Contains(html, "..") {
			t.Errorf("picking %s the well ends a sentence twice:\n%s", asked, html)
		}
	}
}

func TestTheBoxWellOfATaskWithNoBoxSaysTheAgentStartedNone(t *testing.T) {
	html := renderBoxPane(t, runView{})
	if !strings.Contains(html, "The agent has not started a Box yet.") || strings.Contains(html, `aria-label="Boxes"`) || strings.Contains(html, "data-boxterm") {
		t.Errorf("a task with no Box shows:\n%s", html)
	}
	queued := renderBoxPane(t, runView{NotStarted: true})
	if !strings.Contains(queued, `<span class="mo-term-title">Box</span>`) || !strings.Contains(queued, `id="boxsays">Not connected: the Box has not started yet.</span>`) || strings.Contains(queued, "The agent has not started a Box") {
		t.Errorf("a task that has not started shows:\n%s", queued)
	}
	starting := renderBoxPane(t, runView{NotStarted: true, ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxStarting}}})
	if !strings.Contains(starting, `id="boxsays">Box main is starting.</span>`) {
		t.Errorf("a starting task whose Box is starting shows:\n%s", starting)
	}
}

func TestTheBoxTabIsLeftOutForAPersonWhoMayNotSteerAndOnceTheBoxIsGone(t *testing.T) {
	boxes := []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}
	noBoxTab(t, "locked", runView{ShellBoxes: boxes, Locked: "Only people on the repository may steer this task."}, partAgent)
	noBoxTab(t, "gone", runView{ShellBoxes: boxes, ContainersGone: true}, partActivity)
	if v := (runView{ShellBoxes: boxes}); !slices.Contains(v.tabs(), partBox) || v.tabOf(partBox) != partBox {
		t.Errorf("a person who may steer a kept Box gets tabs %v", v.tabs())
	}
}

// noBoxTab checks that v has no Box tab, and that /box opens want and draws its pane.
func noBoxTab(t *testing.T, name string, v runView, want string) {
	t.Helper()
	if slices.Contains(v.tabs(), partBox) {
		t.Errorf("%s: the tabs are %v", name, v.tabs())
	}
	if got := v.tabOf(partBox); got != want {
		t.Errorf("%s: /box opens %s, want %s", name, got, want)
	}
	if got := v.missingTab(partBox); got != want {
		t.Errorf("%s: /box goes to %s, want %s", name, got, want)
	}
	v.Row.ID = "9"
	html := drawBody(t, v, partBox)
	if strings.Contains(html, `data-tab="box"`) || strings.Contains(html, "data-boxterm") || !strings.Contains(html, `<div class="mo-run-pane" data-part="`+want+`">`) {
		t.Errorf("%s: the body has a Box tab or does not show %s:\n%s", name, want, html)
	}
}

func TestEveryTabsPaneIsOnThePageAndOnlyThePickedOneShows(t *testing.T) {
	v := runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}}
	v.Row.ID = "9"
	html := drawBody(t, v, partBox)
	for _, want := range []string{
		`<div class="mo-run-pane" data-part="agent" hidden>`, `<div class="mo-run-pane" data-part="box">`,
		`<div class="mo-run-pane" data-part="activity" hidden>`, `id="term"`, `id="boxterm-main"`,
		`href="/tasks/9/agent" data-tab="agent"`, `href="/tasks/9" data-pane="chat"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the body lacks %s", want)
		}
	}
	if strings.Contains(html, `data-part="result"`) {
		t.Error("the body has a Result pane with nothing to show")
	}
}

func TestThePageStreamKeepsThePickedBoxSoARedrawDoesNotSwapIt(t *testing.T) {
	v := runView{ShellBoxes: []domain.NamedBox{{Name: "api", State: domain.BoxReady}}}
	v.Row.ID = "9"
	if got := runStreamURL(v, partBox); !strings.Contains(got, "box=api") {
		t.Errorf("the Box tab's stream is %s, want it to keep api", got)
	}
	if got := runStreamURL(v, partAgent); strings.Contains(got, "box=") {
		t.Errorf("the Agent tab's stream is %s", got)
	}
}

func TestOnceTheContainersAreGoneTheAgentTabIsLeftOutAndItsAddressOpensResultOrActivity(t *testing.T) {
	gone := runView{ContainersGone: true}
	if slices.Contains(gone.tabs(), partAgent) || gone.missingTab(partAgent) != partActivity || gone.tabOf("") != partActivity {
		t.Errorf("with no result the tabs are %v and /agent goes to %q", gone.tabs(), gone.missingTab(partAgent))
	}
	gone.Outputs = oneOutput(resultView{Name: "v1"})
	if got := gone.missingTab(partAgent); got != partResult || gone.tabOf("") != partResult {
		t.Errorf("with a result /agent goes to %q", got)
	}
	kept := runView{}
	if !slices.Contains(kept.tabs(), partAgent) || kept.missingTab(partAgent) != "" {
		t.Errorf("a kept task's tabs are %v", kept.tabs())
	}
}

func TestADoneTaskWhoseContainersAreGoneSaysReRunOnEveryTabAndTakesNoWords(t *testing.T) {
	v := runView{ContainersGone: true, Message: messageView{Mode: messageGone, Placeholder: goneNote}}
	v.Row.ID = "9"
	v.Row.Group = domain.GroupDone
	html := drawBody(t, v, partActivity)
	if strings.Contains(html, `id="tin"`) || strings.Contains(html, "The task reopens") || !strings.Contains(html, goneNote) {
		t.Errorf("the body of a done task with its Box gone:\n%s", html)
	}
}
