package web

import "testing"

// The Run page calls what a person types to an asking agent a reply, as its ask card does.
func TestTheAskingTaskNamesWhatAPersonTypesAReply(t *testing.T) {
	if got := typePlaceholder(runView{Asking: true}); got != "Type your reply" {
		t.Errorf("placeholder %q", got)
	}
}
