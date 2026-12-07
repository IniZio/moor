package main

import (
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestDoneListsEachDecisionMadeOnABlockedRequestWithWhoDecidedAndForWhat(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	a.report(tk, "41", itemsReport)
	putWatch(a, "Ken", domain.RepoScope(shopWeb), "all", "").has(t, http.StatusOK)
	ids := a.blockedIDs("41")
	inboxDecide(a, "41", ids[0], "allow_repo", false).has(t, http.StatusOK, "Allowed for the repository.")
	inboxDecide(a, "41", ids[1], "dismiss", false).has(t, http.StatusOK, "Dismissed.")

	mia := a.do(get("Mia", "/inbox?list=done"))
	mia.has(t, http.StatusOK, "Allowed fonts.example.com for shop-web", "Dismissed api.example.com for Prompt of 41", "by you", `id="n-done">2<`)
	mia.lacks(t, "by Mia")
	ken := a.do(get("Ken", "/inbox?list=done"))
	ken.has(t, http.StatusOK, "Allowed fonts.example.com for shop-web", "by Mia", `id="n-done">2<`)
	zed := a.do(get("Zed", "/inbox?list=done"))
	zed.has(t, http.StatusOK, `id="n-done">0<`)
	zed.lacks(t, "fonts.example.com")
}
