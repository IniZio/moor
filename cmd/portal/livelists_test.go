package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// taskStreamOf is the stamp a page's task stream starts from. The page must name the stream and the hidden read
// that the stream's tasks event starts.
func taskStreamOf(t *testing.T, page reply, want ...string) string {
	t.Helper()
	page.has(t, http.StatusOK, append([]string{`hx-ext="sse"`, `hx-trigger="`}, want...)...)
	return between(t, page.body, `sse-connect="/api/tasks/events?since=`, `"`)
}

// taskWrite waits for the task stream to tell of the write that write makes, after it has been quiet before.
func taskWrite(t *testing.T, h http.Handler, header map[string]string, stamp string, write func()) {
	t.Helper()
	changes := streamOf(t, h, "/api/tasks/events?since="+url.QueryEscape(stamp), header)
	quiet(t, changes, 1500*time.Millisecond)
	write()
	if f := next(t, changes); f.typ != "tasks" || f.data == "" || f.data == stamp {
		t.Errorf("task event = %+v, stamp was %q", f, stamp)
	}
}

func TestHomeListsFollowTheTaskStreamWhileTheBoxIsLeftAlone(t *testing.T) {
	t.Parallel()
	a := newApp(t, homeWithSpecs(t)).withRepos()
	page := a.do(get("Mia", "/"))
	stamp := taskStreamOf(t, page, `sse:tasks`, `hx-get="/"`, `hx-select="#now"`, `hx-target="#now"`, `hx-swap="morph:outerHTML"`)
	page.has(t, http.StatusOK, `<div class="mo-now" id="now"`)
	page.lacks(t, `id="now-working"`, `hx-select="#main"`)
	taskWrite(t, a.peer().handler, nil, stamp, func() { a.do(startJSON("Ken", "example-org/shop-web", "Fix links")).has(t, http.StatusCreated) })
	now := a.do(hx(get("Mia", "/")))
	now.has(t, http.StatusOK, `id="now"`, `id="now-working"`, `href="/tasks/1"`)
}

func TestSavedTasksListFollowsTheTaskStream(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/sweep.yaml": sweepSpec})
	page := r.do(get("Mia", "/task-specs"))
	stamp := taskStreamOf(t, page, `sse:tasks, watches from:body`, `hx-get="/task-specs"`, `hx-select="#main"`)
	page.has(t, http.StatusOK, "0 ran today")
	taskWrite(t, r.peer().handler, nil, stamp, func() { r.runOn("CVE sweep", "example-org/shop-web").has(t, http.StatusOK) })
	r.do(hx(get("Mia", "/task-specs"))).has(t, http.StatusOK, "1 ran today")
}

func TestSavedTaskRunsTabFollowsTheTaskStreamAndOtherTabsDoNot(t *testing.T) {
	t.Parallel()
	r := newHookRig(t, map[string]string{"tasks/sweep.yaml": sweepSpec})
	page := r.do(get("Mia", "/saved/sweep"))
	stamp := taskStreamOf(t, page, `sse:tasks`, `hx-get="/saved/sweep"`, `hx-select="#sv-panel"`, `hx-select-oob="#sv-tabs"`)
	page.has(t, http.StatusOK, "No runs yet.", `id="sv-tabs"`)
	page.lacks(t, `hx-select="#main"`)
	for _, tab := range []string{"prompt", "versions"} {
		r.do(get("Mia", "/saved/sweep?tab="+tab)).lacks(t, "sse-connect", "sse:tasks")
	}
	taskWrite(t, r.peer().handler, nil, stamp, func() { r.runOn("CVE sweep", "example-org/shop-web").has(t, http.StatusOK) })
	runs := r.do(hx(get("Mia", "/saved/sweep")))
	runs.has(t, http.StatusOK, `id="sv-panel"`, `class="os-table mo-sv-runlist"`, `id="sv-tabs"`)
	runs.lacks(t, "No runs yet.")
}

func TestATryPageFollowsTheTaskStreamInItsArmsAndLeavesTheSaveFormAlone(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	cand, err := r.git.Commit("tighter-prompt", map[string]string{depFile: dependencySpec, prSpecFile: evidenceSpec, majorsFile: majorsSkill})
	if err != nil {
		t.Fatal(err)
	}
	mia := r.as(homeWriter)
	mia.call(req{method: http.MethodPost, path: "/api/tries", body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"tighter-prompt"}`, json: true}).has(t, http.StatusCreated)
	h := &hookRig{app: r.app, fake: r.gh, portal: r.portal}
	byArm := armsOf(h, r.ids(), domain.Commit(cand))
	page := mia.call(get("", "/tries/1"))
	stamp := taskStreamOf(t, page, `sse:tasks`, `hx-get="/tries/1"`, `hx-select="#arms"`)
	page.lacks(t, `hx-select="#main"`, "Transcript")
	taskWrite(t, r.app.handler, map[string]string{"Cookie": "__Host-moor_session=" + mia.cookies["__Host-moor_session"].Value}, stamp, func() { h.ended(string(byArm["base"].ID), "Fail: the lock file did not parse") })
	got := mia.call(hx(get("", "/tries/1")))
	got.has(t, http.StatusOK, `id="arms"`, `id="compare"`, "Transcript")
	if !strings.Contains(got.body, "fail") {
		t.Errorf("the arms do not show the verdict after the write")
	}
}
