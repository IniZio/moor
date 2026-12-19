package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestDontNotifyAgainForTheRepositoryKeepsItsNextRefusalsOutOfTheInboxUntilNotifyAgain(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 3, domain.Running, "Mia"), seeded("44", 4, domain.Running, "Mia"))
	a.report(tk, "41", fontsReport)
	a.do(get("Mia", "/tasks/41")).has(t, http.StatusOK, "Don't notify again for", "&#34;action&#34;:&#34;dismiss_repo&#34;",
		"Stays refused. No task on shop-web puts it in the Inbox.", "Stays refused. It leaves the Inbox for this task.")

	row := a.decideOn("41", 0, "dismiss_repo")
	row.has(t, http.StatusOK, `id="blocked-row-`, `<span class="mo-host-state">Dismissed for this repository</span>`, "Notify again", "Dismissed for the repository.")
	row.lacks(t, "Don't notify again for")
	inboxOf(a, "Mia").lacks(t, "fonts.example.com")

	a.report(tk, "43", fontsReport)
	a.report(tk, "43", itemsReport)
	second := inboxDetails(a, "Mia")
	second.has(t, http.StatusOK, "api.example.com")
	second.lacks(t, "fonts.example.com")
	a.do(get("Mia", "/tasks/43")).has(t, http.StatusOK, "Dismissed for this repository")

	a.decideOn("43", 0, "notify_again").has(t, http.StatusOK, "It shows in the Inbox again the next time it is refused.")
	a.report(tk, "44", fontsReport)
	inboxDetails(a, "Mia").has(t, http.StatusOK, "fonts.example.com")
}

func TestDontNotifyAgainForTheTaskStaysOnItsTaskAndAllowStillReplacesIt(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 3, domain.Running, "Mia"))
	a.report(tk, "41", fontsReport)
	a.decideOn("41", 0, "dismiss").has(t, http.StatusOK, `<span class="mo-host-state">Dismissed</span>`, "Notify again")
	a.report(tk, "43", fontsReport)
	inboxDetails(a, "Mia").has(t, http.StatusOK, "fonts.example.com")

	allowed := a.decideOn("41", 0, "allow_task_spec")
	allowed.has(t, http.StatusOK, "Allowed for this task")
	allowed.lacks(t, "mo-host-state", "Notify again")
}

func TestTheInboxMenuDismissesForTheRepositoryAndDoneSaysForWhich(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	inboxDetails(a, "Mia").has(t, http.StatusOK, ">Allow for<", "Don't notify again for", "&#34;action&#34;:&#34;dismiss_repo&#34;", "&#34;action&#34;:&#34;allow_repo&#34;")
	inboxDecide(a, "41", a.blockedIDs("41")[0], "dismiss_repo", false).has(t, http.StatusOK, "Dismissed for the repository.")
	done := a.do(get("Mia", "/inbox?list=done"))
	done.has(t, http.StatusOK, "Dismissed fonts.example.com for shop-web")
}
