package web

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

// tabLabel is the name of a tab: the result's own, with its version, once a page is published.
func (v runView) tabLabel(k string) string {
	if k == partResult && v.Result != nil {
		return "Result page " + v.Result.Name
	}
	return tabNames[k]
}

// partBox is the tab of a shell in the task's Box.
const partBox = "box"

var tabNames = map[string]string{partResult: "Result", partAgent: "Agent", partBox: "Box", partActivity: "Activity"}

// partLinkNames name the part a failure links to, which opens its steps in Activity or the terminal.
var partLinkNames = map[string]string{partSetup: "Setup", partAgent: "Agent", partReview: "Self-check", partAnswer: "Reply"}

// tabs lists the tabs of the stage: Result only once there is something to show on it.
func (v runView) tabs() []string {
	if v.showsResult() {
		return allTabs
	}
	return allTabs[:len(allTabs)-1]
}

// allTabs are every tab a task can show. Result is last: it is the end of the task.
var allTabs = []string{partAgent, partBox, partActivity, partResult}

// showsResult says the Result tab is worth showing: a result page is published, or something has left the Box.
func (v runView) showsResult() bool { return v.Result != nil || len(v.Produced.Items) > 0 }

// tabKey is the tab a part's address opens: the steps of Set up, Self-check and Reply are all in Activity.
func tabKey(part string) string {
	switch part {
	case partSetup, partReview, partAnswer:
		return partActivity
	}
	return part
}

// tabOf is the tab a page opens on when its address names none.
func (v runView) tabOf(part string) string {
	switch {
	case part != "" && (part != partResult || v.showsResult()):
		return tabKey(part)
	case v.Result != nil && !v.Live:
		return partResult
	case v.has(partAgent) || !v.has(partSetup):
		return partAgent
	}
	return partActivity
}
