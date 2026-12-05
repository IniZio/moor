package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// tryOf is the held-out Try the run page's line and the compare page speak of.
func (r *heldOutRig) tryOf(t *testing.T) string {
	t.Helper()
	_, db := r.app.tasks()
	runs, err := db.HeldOutsOf(context.Background(), r.task)
	if err != nil || len(runs) != 1 || len(runs[0].Tries) != 1 {
		t.Fatalf("held-out runs %+v, %v", runs, err)
	}
	return strconv.FormatInt(int64(runs[0].Tries[0]), 10)
}

func TestTheRunPageShowsTheHeldOutRunOfTheMergeBesideTheMergedLine(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	mia, try := r.as(homeWriter), r.tryOf(t)
	page := "/tasks/" + string(r.task)
	running := mia.call(get("", page))
	running.has(t, http.StatusOK, "Home change on moor/task-"+string(r.task)+"-p1", "Merged into main as "+r.to.Short(),
		"Held-out running, 0 of 1 case")
	running.lacks(t, "Merged into main as "+r.to.Short()+" by", `href="/tries/`+try+`"`)

	r.hook.ended(string(r.byArm["cand"].ID), "Fail: the lock file was not read")
	r.hook.ended(string(r.byArm["base"].ID), "Pass: two majors bumped")
	r.portal.heldOut.judge(context.Background())
	r.portal.heldOut.judge(context.Background())
	revert := r.asks()[1]
	mia.call(get("", page)).has(t, http.StatusOK, "Held-out lost 1 of 1 case, revert asked above", `href="#ask-`+strconv.FormatInt(revert.ID, 10)+`"`, `class="held lost"`)

	r.answer(revert, "Keep the change").has(t, http.StatusOK)
	kept := mia.call(get("", page))
	kept.has(t, http.StatusOK, "Held-out lost 1 of 1 case", `href="/tries/`+try+`"`)
	kept.lacks(t, "revert asked above")
}

func TestTheRunPageSaysAKeptHeldOutRunKeptAndAnUnansweredOneUnjudged(t *testing.T) {
	t.Parallel()
	kept := mergeProposal(t)
	kept.hook.ended(string(kept.byArm["cand"].ID), "Pass: two majors bumped")
	kept.hook.ended(string(kept.byArm["base"].ID), "Pass: two majors bumped")
	kept.portal.heldOut.judge(context.Background())
	kept.as(homeWriter).call(get("", "/tasks/"+string(kept.task))).has(t, http.StatusOK, `class="held kept"`, "Held-out kept, 0 losses in 1 case", `href="/tries/`+kept.tryOf(t)+`"`)

	un := mergeProposal(t)
	un.hook.ended(string(un.byArm["cand"].ID), "Note: nothing to check")
	un.hook.ended(string(un.byArm["base"].ID), "Note: nothing to check")
	un.portal.heldOut.judge(context.Background())
	un.as(homeWriter).call(get("", "/tasks/"+string(un.task))).has(t, http.StatusOK, `class="held unjudged"`, "Held-out unjudged, 1 of 1 case had no pass or fail")
}

func TestTheCompareOfAHeldOutTryIsTitledAfterTheMergeItJudged(t *testing.T) {
	t.Parallel()
	r := mergeProposal(t)
	r.lose()
	try := r.tryOf(t)
	page := r.as(homeWriter).call(get("", "/tries/"+try))
	page.has(t, http.StatusOK, "Held-out #"+try, "after merge "+r.to.Short(),
		"Ran in the background after the merge", `<a class="lnk" href="/tasks/`+string(r.byArm["cand"].ID)+`/agent">Transcript</a>`,
		`href="/tasks/`+string(r.task)+`"`)
	page.lacks(t, "Try #"+try)
}

func TestTheCompareOfAnOrdinaryTryKeepsItsTitle(t *testing.T) {
	t.Parallel()
	r := newTryRig(t)
	r.as(homeWriter).call(req{method: http.MethodPost, path: "/api/tries", body: `{"spec":"Dependency check","cases":["example-org/shop-web"],"home_ref":"main"}`, json: true}).has(t, http.StatusCreated)
	body := r.as(homeWriter).call(get("", "/tries/1")).body
	if !strings.Contains(body, "Try #1") || strings.Contains(body, "Held-out") {
		t.Errorf("an ordinary Try's page: %s", body)
	}
}
