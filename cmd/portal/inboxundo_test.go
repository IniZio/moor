package main

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// undoButton reads the toast's Undo button as the browser would act on it: the verb, the path and the form it sends.
func undoButton(t *testing.T, body string) (method, path string, form url.Values) {
	t.Helper()
	tag := regexp.MustCompile("<button[^>]*os-toast-action[^>]*>").FindString(body)
	if tag == "" {
		t.Fatalf("no Undo button in %s", body)
	}
	m := regexp.MustCompile("hx-(post|put)=\"([^\"]*)\"").FindStringSubmatch(tag)
	v := regexp.MustCompile("hx-vals=\"([^\"]*)\"").FindStringSubmatch(tag)
	if m == nil || v == nil {
		t.Fatalf("an Undo button with no request: %s", tag)
	}
	var vals map[string]string
	if err := json.Unmarshal([]byte(html.UnescapeString(v[1])), &vals); err != nil {
		t.Fatal(err)
	}
	form = url.Values{}
	for k, val := range vals {
		form.Set(k, val)
	}
	return strings.ToUpper(m[1]), html.UnescapeString(m[2]), form
}

func TestMarkDoneOnOneCardOffersUndoThatPutsTheCardBackWithTheBadge(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	a.seed(endedAt("51", 1, domain.Done, "Mia"), endedAt("52", 2, domain.Done, "Mia"))
	htmx := map[string]string{"HX-Request": "true"}
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(2))

	res := a.do(req{method: http.MethodPost, path: "/inbox/tasks/51/done", person: "Mia", headers: htmx})
	res.has(t, http.StatusOK, "Marked done. Moved to Done.", "os-toast-action", oobWaiting(1))
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(1), "Prompt of 52")
	inboxOf(a, "Mia").lacks(t, "Prompt of 51")

	method, path, form := undoButton(t, res.body)
	if method != http.MethodPost || path != "/inbox/done/undo" {
		t.Fatalf("Undo sends %s %s, want POST /inbox/done/undo, the path Mark all done uses", method, path)
	}
	back := a.do(req{method: method, path: path, person: "Mia", headers: htmx, form: form})
	back.has(t, http.StatusOK, "Put back 1 in Waiting.", oobWaiting(2), "Prompt of 51", "Prompt of 52")
	inboxOf(a, "Mia").has(t, http.StatusOK, waiting(2), "Prompt of 51")
	a.do(get("Mia", "/inbox?list=done")).lacks(t, "Prompt of 51")
}

func TestStopWatchingOffersUndoThatWatchesAgainAndWatchingOffersNone(t *testing.T) {
	t.Parallel()
	a := inboxApp(t)
	runningPlain(t, a, "")
	scope := domain.RepoScope(shopWeb)
	watch := putWatch(a, "Ken", scope, "all", "")
	watch.has(t, http.StatusOK, "You watch")
	watch.lacks(t, "os-toast-action")
	stop := putWatch(a, "Ken", scope, "participating", "")
	stop.has(t, http.StatusOK, "You no longer watch example-org/shop-web", "os-toast-action")
	a.do(get("Ken", "/repos")).lacks(t, "&#34;level&#34;:&#34;participating&#34;")

	method, path, form := undoButton(t, stop.body)
	if method != http.MethodPut || path != "/api/notify/levels" {
		t.Fatalf("Undo sends %s %s, want PUT /api/notify/levels", method, path)
	}
	form.Set("view", "")
	again := a.do(req{method: method, path: path, person: "Ken", headers: map[string]string{"HX-Request": "true"}, form: form})
	again.has(t, http.StatusOK, "You watch example-org/shop-web")
	again.lacks(t, "os-toast-action")
	a.do(get("Ken", "/repos")).has(t, http.StatusOK, "&#34;level&#34;:&#34;participating&#34;")
}

func TestAnswersAndDecisionsFromTheInboxOfferNoUndo(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	a.report(tk, "41", askedReport)
	id := runningPlain(t, a, "")
	var ask struct{ ID int64 }
	made := a.do(askReq(id, a.taskToken(id), "k1", "Hello or howdy?"))
	if err := json.Unmarshal([]byte(made.body), &ask); err != nil {
		t.Fatal(err)
	}
	htmx := map[string]string{"HX-Request": "true"}
	ids := a.blockedIDs("41")
	path := "/inbox/tasks/" + id + "/asks/" + strconv.FormatInt(ask.ID, 10) + "/answer"
	for _, res := range []struct {
		r    reply
		want string
	}{
		{inboxDecide(a, "41", ids[0], "dismiss", false), "Dismissed."},
		{inboxDecide(a, "41", ids[1], "allow_task", false), "Allowed for this task."},
		{a.do(req{method: http.MethodPost, path: path, person: "Mia", headers: htmx, form: url.Values{"pick": {"howdy"}}}), "Moved to Done."},
	} {
		res.r.has(t, http.StatusOK, res.want)
		res.r.lacks(t, "os-toast-action")
	}
}
