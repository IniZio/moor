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
