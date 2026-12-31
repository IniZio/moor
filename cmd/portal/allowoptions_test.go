package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

const dependabotReport = `{"task":"51","host":"api.github.com","port":443,"method":"GET","path":"/repos/example-org/shop-web/dependabot/alerts",` +
	`"rule":"task-host","entry":"GET /repos/example-org/shop-web/dependabot/alerts","reason":"request_not_allowed"}`

// pressAs presses a choice on the task's blocked row n as who, the way the Run page's button does.
func (a *app) pressAs(who, task string, n int, action string) reply {
	a.t.Helper()
	var snap blockedSnap
	got := a.do(get("Mia", "/api/tasks/"+task))
	if err := json.Unmarshal([]byte(got.body), &snap); err != nil || len(snap.Blocked) <= n {
		a.t.Fatalf("snapshot %v: %s", err, got.body)
	}
	path := "/api/tasks/" + task + "/blocked/" + strconv.FormatInt(snap.Blocked[n].ID, 10)
	return a.do(req{method: http.MethodPost, path: path, person: who, form: map[string][]string{"action": {action}}, headers: map[string]string{"HX-Request": "true"}})
}

func hostRule(p wire.Policy, host string) (wire.PolicyRule, bool) {
	got := rulesFor(p, host)
	if len(got) != 1 {
		return wire.PolicyRule{}, false
	}
	return got[0], true
}

func TestARefusedHostRowOffersThisRepositoryAndThisBoxAndNoAlways(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	before := a.current()
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, ">This repository<", ">This Box<", "&#34;action&#34;:&#34;allow_box&#34;")
	page.lacks(t, ">Always<", ">This saved task<", `"action":"allow"}`)
	if got := a.decideOn("41", 0, "allow"); got.code != http.StatusBadRequest {
		t.Errorf("the old Always action answered %d %s", got.code, got.body)
	}
	if after := a.current(); after.Version != before.Version {
		t.Errorf("settings moved from v%d to v%d", before.Version, after.Version)
	}
}

func TestAnAskListRowOffersThisTaskAlone(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", askedReport)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`, ">This task<", "&#34;action&#34;:&#34;allow_task&#34;")
	page.lacks(t, ">Always<", "&#34;allow_repo&#34;", ">This saved task<", ">This Box<")
	a.decideOn("41", 0, "allow_box").has(t, http.StatusConflict)
}

func TestThisTaskSpecOnASavedSpecSavesItsNextVersionAndTheRunGetsTheHostAtItsNextPolicyRead(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.sweepTask("51", advisorySpec)
	other := fromSpec(seeded("52", 5, domain.Running, "Mia"), "cve-sweep")
	other.SpecVersion = 1
	a.seed(other)
	a.report(tk, "51", fontsReport)
	before := a.current()
	if _, ok := hostRule(a.boxPolicy(tk, "51"), "fonts.example.com"); ok {
		t.Fatal("fonts.example.com is allowed before the Allow")
	}
	a.pressAs("Ana", "51", 0, "allow_task_spec").has(t, http.StatusOK, "Added fonts.example.com to tasks/cve-sweep.yaml as v2")
	v, err := a.store().LatestTaskSpec(context.Background(), sweepFile)
	if err != nil || v.N != 2 || !strings.Contains(v.Text, "    - fonts.example.com\n") || v.SavedBy != "Ana" ||
		v.Note != "Allow, This task spec on blocked request fonts.example.com GET /css of task #51" {
		t.Fatalf("%s v%d by %s, note %q (%v):\n%s", sweepFile, v.N, v.SavedBy, v.Note, err, v.Text)
	}
	r, ok := hostRule(a.boxPolicy(tk, "51"), "fonts.example.com")
	if !ok || r.Credential != "" || !slices.Equal(r.Allow, []string{"GET|HEAD /**"}) {
		t.Errorf("task 51's fonts.example.com rule %+v (%v), want the host line with no credential", r, ok)
	}
	if _, ok := hostRule(a.boxPolicy(tk, "52"), "fonts.example.com"); ok {
		t.Error("task 52, also running from v1, got the host")
	}
	if got := a.loadTask("51"); got.SpecVersion != 1 {
		t.Errorf("task 51 moved to spec v%d", got.SpecVersion)
	}
	if after := a.current(); after.Version != before.Version {
		t.Errorf("settings moved from v%d to v%d", before.Version, after.Version)
	}
	page := a.do(get("Mia", "/tasks/51"))
	page.has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed for this saved task")
	page.lacks(t, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`)
}

func TestThisTaskSpecOnAForgeHostWritesTheRefusedRequestAndOffersNoRepository(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.sweepTask("51", advisorySpec)
	a.report(tk, "51", dependabotReport)
	page := a.do(get("Mia", "/tasks/51"))
	page.has(t, http.StatusOK, ">This saved task<")
	page.lacks(t, "&#34;allow_repo&#34;", ">Always<")
	a.pressAs("Ana", "51", 0, "allow_task_spec").has(t, http.StatusOK, "Added api.github.com")
	v, err := a.store().LatestTaskSpec(context.Background(), sweepFile)
	if err != nil || v.N != 2 || !strings.Contains(v.Text, "GET /advisories/**") || !strings.Contains(v.Text, "GET /repos/example-org/shop-web/dependabot/alerts") {
		t.Fatalf("%s v%d (%v):\n%s", sweepFile, v.N, err, v.Text)
	}
	allowed := false
	for _, r := range rulesFor(a.boxPolicy(tk, "51"), "api.github.com") {
		allowed = allowed || slices.Contains(r.Allow, "GET /repos/example-org/shop-web/dependabot/alerts")
	}
	if !allowed {
		t.Error("the run's policy does not allow the refused request on api.github.com")
	}
}

// pressOn presses a choice on the task's blocked row of host as who.
func (a *app) pressOn(who, task, host, action string) reply {
	a.t.Helper()
	var snap blockedSnap
	got := a.do(get("Mia", "/api/tasks/"+task))
	if err := json.Unmarshal([]byte(got.body), &snap); err != nil {
		a.t.Fatalf("snapshot %v: %s", err, got.body)
	}
	for _, b := range snap.Blocked {
		if strings.HasPrefix(b.Request, host) {
			path := "/api/tasks/" + task + "/blocked/" + strconv.FormatInt(b.ID, 10)
			return a.do(req{method: http.MethodPost, path: path, person: who, form: map[string][]string{"action": {action}}, headers: map[string]string{"HX-Request": "true"}})
		}
	}
	a.t.Fatalf("task %s has no blocked row of %s: %s", task, host, got.body)
	return reply{}
}

func TestASavedTaskRunAPersonStartedOffersTheSavedTaskAndTheBoxAndEachWritesItsOwnDocument(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	if _, err := a.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: sweepFile, Text: advisorySpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	run := fromSpec(seeded("51", 5, domain.Running, "Mia"), "cve-sweep")
	run.StartedBy, run.Event, run.SpecVersion = "Mia", nil, 1
	a.seed(run)
	a.report(tk, "51", fontsReport)
	a.report(tk, "51", cdnReport)
	a.do(get("Mia", "/tasks/51")).has(t, http.StatusOK, ">This saved task<", ">This Box<", "&#34;action&#34;:&#34;allow_task_spec&#34;", "&#34;action&#34;:&#34;allow_box&#34;")
	a.do(get("Ana", "/tasks/51")).lacks(t, ">This Box<")

	a.pressOn("Mia", "51", "fonts.example.com", "allow_task_spec").has(t, http.StatusOK, "Added fonts.example.com to tasks/cve-sweep.yaml as v2")
	a.pressOn("Mia", "51", "cdn.example.com", "allow_box").has(t, http.StatusOK, "Added cdn.example.com to the lines of this Box as v1")
	spec, err := a.store().LatestTaskSpec(context.Background(), sweepFile)
	if err != nil || spec.N != 2 || !strings.Contains(spec.Text, "fonts.example.com") || strings.Contains(spec.Text, "cdn.example.com") {
		t.Errorf("%s v%d (%v), want v2 with fonts.example.com alone:\n%s", sweepFile, spec.N, err, spec.Text)
	}
	lines, err := a.store().LatestTaskSpec(context.Background(), domain.BoxSpecFile("51"))
	if err != nil || lines.N != 1 || !strings.Contains(lines.Text, "cdn.example.com") || strings.Contains(lines.Text, "fonts.example.com") {
		t.Errorf("the Box's lines v%d (%v), want v1 with cdn.example.com alone:\n%s", lines.N, err, lines.Text)
	}
	for _, host := range []string{"fonts.example.com", "cdn.example.com"} {
		if _, ok := hostRule(a.boxPolicy(tk, "51"), host); !ok {
			t.Errorf("task 51 is refused %s after its Allow", host)
		}
	}
}

func TestThisBoxOnAForgeHostWritesTheRefusedRequestAndOffersNoRepository(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.startOwn("61")
	a.report(tk, "61", strings.Replace(dependabotReport, `"task":"51"`, `"task":"41"`, 1))
	page := a.do(get("Mia", "/tasks/61"))
	page.has(t, http.StatusOK, ">This Box<")
	page.lacks(t, "&#34;allow_repo&#34;", ">Always<")
	a.pressAs("Mia", "61", 0, "allow_box").has(t, http.StatusOK, "Added api.github.com")
	v, err := a.store().LatestTaskSpec(context.Background(), domain.BoxSpecFile("61"))
	if err != nil || v.N != 1 || !strings.Contains(v.Text, "GET /repos/example-org/shop-web/dependabot/alerts") {
		t.Fatalf("the Box's lines v%d (%v):\n%s", v.N, err, v.Text)
	}
	allowed := false
	for _, r := range rulesFor(a.boxPolicy(tk, "61"), "api.github.com") {
		allowed = allowed || slices.Contains(r.Allow, "GET /repos/example-org/shop-web/dependabot/alerts")
	}
	if !allowed {
		t.Error("the run's policy does not allow the refused request on api.github.com")
	}
}

func TestThisBoxOnATaskWithItsOwnSpecWritesTheBoxsLinesAndLeavesTheSpec(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.startOwn("61")
	a.report(tk, "61", fontsReport)
	a.pressAs("Mia", "61", 0, "allow_box").has(t, http.StatusOK, "Added fonts.example.com to the lines of this Box as v1")
	v, err := a.store().LatestTaskSpec(context.Background(), domain.BoxSpecFile("61"))
	if err != nil || v.N != 1 || !strings.Contains(v.Text, "  hosts:\n    - fonts.example.com\n") || v.SavedBy != "Mia" {
		t.Fatalf("the Box's lines v%d by %s (%v):\n%s", v.N, v.SavedBy, err, v.Text)
	}
	if got := a.loadTask("61"); got.SpecVersion != 1 {
		t.Errorf("task 61 holds spec v%d, want v1 kept", got.SpecVersion)
	}
	if r, ok := hostRule(a.boxPolicy(tk, "61"), "fonts.example.com"); !ok || r.Credential != "" {
		t.Errorf("task 61's fonts.example.com rules %+v, want one with no credential", rulesFor(a.boxPolicy(tk, "61"), "fonts.example.com"))
	}
}

func TestOnlyAPersonSignedInAsThemselvesPressesThisBox(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.startOwn("61")
	a.report(tk, "61", fontsReport)
	a.pressAs("agent", "61", 0, "allow_box").has(t, http.StatusConflict, "a person")
	if _, err := a.store().LatestTaskSpec(context.Background(), domain.BoxSpecFile("61")); err == nil {
		t.Error("the agent's Allow wrote the Box's lines")
	}
}

func TestARowAllowedAlwaysBeforeTheCutoverStillShowsSoAndKeepsItsSettingsLine(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.report(tk, "41", fontsReport)
	list, err := a.store().BlockedRequests(context.Background(), "41")
	if err != nil || len(list) != 1 {
		t.Fatalf("blocked %+v %v", list, err)
	}
	if err := a.store().DecideBlocked(context.Background(), []domain.BlockedID{list[0].ID}, domain.Allowed, "Ana", list[0].LastAt); err != nil {
		t.Fatal(err)
	}
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, "Blocked requests, all allowed", "Allowed always, in settings")
	page.lacks(t, `>Allow<svg class="os-icon" aria-hidden="true" data-glyph="chevron-down">`)
}
