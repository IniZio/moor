package web

import "testing"

// The foot box is hidden while a question is open, so an asking task's placeholder is the plain one.
func TestTheAskingTaskKeepsThePlainTypingPlaceholder(t *testing.T) {
	if got := typePlaceholder(runView{Asking: true}); got != "Type to the agent" {
		t.Errorf("placeholder %q", got)
	}
}
