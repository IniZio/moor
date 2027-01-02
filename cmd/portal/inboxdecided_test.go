package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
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

func (h heldRig) decideOnBox(t *testing.T, host, action string) reply {
	t.Helper()
	list, err := h.store.BlockedRequests(context.Background(), h.b.Key)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(b domain.BlockedRequest) bool { return b.Host == host })
	if i < 0 {
		t.Fatalf("Box %s has no refusal of %s in %+v", h.b.Name, host, list)
	}
	return h.do(req{method: http.MethodPost, path: "/inbox/blocked/" + strconv.FormatInt(int64(list[i].ID), 10), person: "kai", form: map[string][]string{"action": {action}}})
}

func TestDoneListsWhatTheMakerOfAHeldBoxDecidedOnItsRefusalsUntilTheBoxIsDeleted(t *testing.T) {
	t.Parallel()
	h := newHeldRig(t)
	h.refusedOn(t, h.b.Key, h.box, fontsReport)
	h.refusedOn(t, h.b.Key, h.box, itemsReport)
	h.decideOnBox(t, "fonts.example.com", "allow_box").has(t, http.StatusOK, "Allowed for this Box.", oobWaiting(1), `id="n-done" hx-swap-oob="true">1<`)
	dismissed := h.decideOnBox(t, "api.example.com", "dismiss")
	dismissed.has(t, http.StatusOK, "Dismissed.", oobWaiting(0), `id="n-done" hx-swap-oob="true">2<`)
	dismissed.lacks(t, "os-toast-action")

	done := h.do(get("kai", "/inbox?list=done"))
	done.has(t, http.StatusOK, "Allowed fonts.example.com for Box api", "Dismissed api.example.com for Box api", "by you", `class="mo-dl-row" href="/boxes/api"`, waiting(0), `id="n-done">2<`)
	theirs := h.do(get("Mia", "/inbox?list=done"))
	theirs.has(t, http.StatusOK, `id="n-done">0<`)
	theirs.lacks(t, "fonts.example.com", "api.example.com")

	h.sql("UPDATE boxes SET state = 'deleted' WHERE key = '" + string(h.b.Key) + "'")
	gone := h.do(get("kai", "/inbox?list=done"))
	gone.has(t, http.StatusOK, `id="n-done">0<`)
	gone.lacks(t, "fonts.example.com")
}
