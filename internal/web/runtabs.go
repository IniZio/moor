package web

// partResult is the tab that shows the result page. It is not a part of the run, so it has no steps.
const partResult = "result"

// partActivity is the tab of everything that happened to the task but is not said in the conversation: every step, in order.
const partActivity = "activity"

var tabNames = map[string]string{partResult: "Result", partAgent: "Terminal", partActivity: "Activity"}

// partLinkNames name the part a failure links to, which opens its steps in Activity or the terminal.
var partLinkNames = map[string]string{partSetup: "Setup", partAgent: "Terminal", partReview: "Self-check", partAnswer: "Reply"}

// tabs lists the tabs of the stage, which every task has.
func (v runView) tabs() []string { return []string{partResult, partAgent, partActivity} }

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
	case part != "":
		return tabKey(part)
	case v.Result != nil && !v.Live:
		return partResult
	case v.has(partAgent) || !v.has(partSetup):
		return partAgent
	}
	return partActivity
}
