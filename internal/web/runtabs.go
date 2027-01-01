package web

import (
	"slices"
	"strconv"

	"github.com/IniZio/moor/internal/domain"
)

// partResult is the tab that shows the result page. It is not a part of the run, so it has no steps.
const partResult = "result"

// partActivity is the tab of everything that happened to the task but is not said in the conversation: every step, in order.
const partActivity = "activity"

// The two panes of a narrow page: the conversation, and the stage with one of its tabs.
const (
	paneChat  = "chat"
	paneStage = "stage"
)

// paneOf is the pane a narrow page shows for the part its address names: the conversation for none.
func paneOf(part string) string {
	if part == "" {
		return paneChat
	}
	return paneStage
}

// paneFor is the pane a narrow page shows for the part its address names: the conversation for none, or for a Result
// tab with nothing on it.
func (v runView) paneFor(part string) string {
	if part == partResult && !v.showsResult() {
		return paneChat
	}
	return paneOf(part)
}

// tabLabel is the name of a tab: the one output's own, with its version, or how many there are.
func (v runView) tabLabel(k string) string {
	switch {
	case k != partResult || v.result() == nil:
		return tabNames[k]
	case len(v.Outputs) > 1:
		return "Outputs " + strconv.Itoa(len(v.Outputs))
	}
	return v.Outputs[0].Title + " " + v.result().Name
}

// paneLabel is the tab's name in the switch of a narrow page.
func (v runView) paneLabel(k string) string {
	if k == partResult && len(v.Outputs) > 1 {
		return "Outputs"
	}
	return tabNames[k]
}

// partBox is the tab of a shell in the task's Box.
const partBox = "box"

// partScreen is the tab of the display of the task's Box.
const partScreen = domain.ScreenPart

// partTry is the tab of the arm of a Try that measured the task.
const partTry = "try"

var tabNames = map[string]string{partResult: "Result", partAgent: "Agent", partScreen: "Screen", partBox: "Box", partActivity: "Activity", partTry: "Try"}

// failTab is the tab a failure's link opens, and names: the tab of the part that failed, or the tab the page opens on
// when the task does not show that one, such as Agent once the containers are removed.
func (v runView) failTab() string { return v.tabOf(v.Fail.Key) }

// failLinkPart is the address part of a failure's link: the failed part itself, so Activity opens on its steps, unless
// the page would not show it.
func failLinkPart(v runView) string {
	if tab := v.failTab(); tab != tabKey(v.Fail.Key) {
		return tab
	}
	return v.Fail.Key
}

// tabs lists the tabs of the stage: Agent only while the task's containers are kept, as the portal keeps nothing of
// the agent's screen once they are removed, Screen only while the person may watch a kept Box or one yet to start, Box
// only while it may give the person a shell, Result only once there is something to show on it, and Try only for a task a Try measured.
func (v runView) tabs() []string {
	out := make([]string, 0, len(allTabs))
	for _, k := range allTabs {
		if (k == partAgent && v.ContainersGone) || (k == partScreen && !v.showsScreen()) || (k == partBox && !v.showsBox()) || (k == partResult && !v.showsResult()) || (k == partTry && !v.showsTry()) {
			continue
		}
		out = append(out, k)
	}
	return out
}

// showsBox says the Box tab is worth showing: the person may steer the task and enter its Box, which is still kept.
func (v runView) showsBox() bool { return v.Locked == "" && !v.ContainersGone }

// showsScreen says the Screen tab is worth showing: the person may watch the task, its containers are kept, and it has
// a Box or has not started yet.
func (v runView) showsScreen() bool {
	return v.ScreenLocked == "" && !v.ContainersGone && (len(v.ShellBoxes) > 0 || v.NotStarted)
}

// allTabs are every tab a task can show. Result is the end of the task, and Try, which is about the arm and not the task, follows it.
var allTabs = []string{partAgent, partScreen, partBox, partActivity, partResult, partTry}

// showsTry says the Try tab is worth showing: a Try measured the task.
func (v runView) showsTry() bool { return v.Try != nil }

// showsResult says the Result tab is worth showing: a result page is published, or something has left the Box.
func (v runView) showsResult() bool { return v.result() != nil || len(v.Produced.Items) > 0 }

// tabKey is the tab a part's address opens: the steps of Set up, Self-check and Reply are all in Activity.
func tabKey(part string) string {
	switch part {
	case partSetup, partReview, partAnswer:
		return partActivity
	}
	return part
}

// activityPart is the part whose steps Activity opens: the one the address names when its steps are in Activity.
func activityPart(part string) string {
	if tabKey(part) == partActivity {
		return part
	}
	return partActivity
}

// tabOf is the tab a page opens on when its address names none, or names one the task does not show. With no Agent
// tab, that is Result when there is one.
func (v runView) tabOf(part string) string {
	tabs := v.tabs()
	agent := slices.Contains(tabs, partAgent)
	switch {
	case part != "" && slices.Contains(tabs, tabKey(part)):
		return tabKey(part)
	case v.result() != nil && !v.Live, !agent && v.showsResult():
		return partResult
	case agent && (v.has(partAgent) || !v.has(partSetup)):
		return partAgent
	}
	return partActivity
}

// missingTab is where an address of the Agent, Screen, Box or Try tab goes when the task does not show it: Box to Agent when that
// shows, and any to the tab the page opens on. It is empty when the tab shows, or the part is another.
func (v runView) missingTab(part string) string {
	switch {
	case part != partAgent && part != partScreen && part != partBox && part != partTry, slices.Contains(v.tabs(), part):
		return ""
	case part == partBox && slices.Contains(v.tabs(), partAgent):
		return partAgent
	}
	return v.tabOf("")
}
