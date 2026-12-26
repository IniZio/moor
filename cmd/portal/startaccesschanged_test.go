package main

import (
	"net/http"
	"testing"
)

// A task that started with read and got push from an applied ask, by Apply or by Allow for prompts here, says on its
// page that an ask set its access, and no longer says it is the access it was picked with.
func TestAnAppliedAskChangesTheGitHubAccessRowToSayItSetItAndHowTheTaskStarted(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"Apply", allowPrompts} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			a, _ := accessApp(t)
			ask := a.proposePush("61", a.startOwn("61"))
			a.do(get("Mia", "/tasks/61")).has(t, http.StatusOK, "picked when it started")
			a.answerAsk("61", ask.ID, answer).has(t, http.StatusOK)
			page := a.do(get("Mia", "/tasks/61"))
			page.has(t, http.StatusOK, "read, push", "set by an applied ask, after starting with the access picked")
			page.lacks(t, "picked when it started")
		})
	}
}
