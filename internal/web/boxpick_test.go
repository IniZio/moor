package web

import (
	"context"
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
	{Name: "db", State: domain.BoxFailed, Detail: "setup exited 2"},
}

func TestTheBoxTabListsEveryBoxWithItsStateAndShellsIntoThePickedOneThatRuns(t *testing.T) {
	html := renderBoxPane(t, runView{ShellBoxes: paneBoxes})
	for _, want := range []string{
		"main <span class=\"mo-muted\">closed</span>", "api <span class=\"mo-muted\">running</span>",
		"web <span class=\"mo-muted\">starting</span>", "db <span class=\"mo-muted\">failed</span>",
		`href="/tasks/9/box?box=web"`,
		`id="boxterm-api"`, `data-box="api"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("with main closed the pane lacks %s:\n%s", want, html)
		}
	}
	if i := strings.Index(html, `aria-current="page"`); i < 0 || !strings.HasPrefix(html[strings.LastIndex(html[:i], "<a"):], `<a class="os-tabs-tab" href="/tasks/9/box?box=api"`) {
		t.Errorf("the running api is not the picked Box:\n%s", html)
	}
	both := renderBoxPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: "api", State: domain.BoxReady}, {Name: domain.MainBox, State: domain.BoxReady}}})
	if !strings.Contains(both, `id="boxterm-main"`) {
		t.Errorf("with main running the pane picks another:\n%s", both)
	}
}

func TestTheBoxTabSaysWhyAPickedBoxThatDoesNotRunHasNoShell(t *testing.T) {
	for asked, says := range map[string]string{
		"main": "Box main closed.",
		"web":  "Box web is starting.",
		"db":   "Box db failed to start: setup exited 2.",
		"nope": `id="boxterm-api"`,
	} {
		html := renderBoxPane(t, runView{ShellBoxes: paneBoxes, AskedBox: asked})
		if !strings.Contains(html, says) {
			t.Errorf("picking %s the pane does not say %q:\n%s", asked, says, html)
		}
		if asked != "nope" && strings.Contains(html, "data-boxterm") {
			t.Errorf("picking %s, which does not run, opens a shell", asked)
		}
	}
}

func TestTheBoxTabOfATaskWithNoBoxSaysTheAgentStartedNoneAndALockedOneWhy(t *testing.T) {
	html := renderBoxPane(t, runView{})
	if !strings.Contains(html, "The agent has not started a Box yet.") || strings.Contains(html, `aria-label="Boxes"`) || strings.Contains(html, "data-boxterm") {
		t.Errorf("a task with no Box shows:\n%s", html)
	}
	locked := renderBoxPane(t, runView{ShellBoxes: []domain.NamedBox{{Name: domain.MainBox, State: domain.BoxReady}}, Locked: "Only people on the repository may steer this task."})
	if !strings.Contains(locked, "Only people on the repository may steer this task.") || strings.Contains(locked, "data-boxterm") {
		t.Errorf("a person who may not steer gets:\n%s", locked)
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
