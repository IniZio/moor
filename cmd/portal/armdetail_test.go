package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

// armDetailRig is Try 1 of two arms, as countsRig is, with what a reader may not see: the candidate's copies hold in
// shop-web branch deps/a with a pull request, and in shop-lib branch deps/c of two commits with a pull request of its own,
// and 202, which task 201 started, kept a proposal that changes two files of the home and one that edits its own saved task,
// Regression check, whose file name is not its name. Tasks 201 and 202 spent different amounts. Task 301 is of no Try.
func armDetailRig(t *testing.T) *tryRig {
	t.Helper()
	r := newTryRig(t)
	check := startedInArm("202", "201", "201", 5, 15)
	check.Spec = &domain.Spec{Name: "Regression check", File: domain.SavedSpecDir + "regression-check.yaml"}
	r.app.seed(armTaskAt("201", "201", 0, 20), check, armTaskAt("203", "203", 0, 8),
		fromSpec(seeded("301", 1, domain.Done, "Mia"), "dependency-check"))
	db, ctx := r.app.store(), context.Background()
	web := domain.ShadowMade{
		Branches: []domain.ShadowBranch{{Name: "deps/a", SHA: "a1", Subjects: []string{"Bump lodash in the shop"}}},
		Pulls:    []domain.ShadowPull{{Number: 91, Title: "Bump lodash", Head: "deps/a", Base: "main"}},
	}
	lib := domain.ShadowMade{
		Branches: []domain.ShadowBranch{{Name: "deps/c", SHA: "c1", Subjects: []string{"Rewrite the lib secretly", "Second secret change"}}},
		Pulls:    []domain.ShadowPull{{Number: 7, Title: "Secret lib rewrite", Head: "deps/c", Base: "main"}},
	}
	for repo, made := range map[domain.Repo]domain.ShadowMade{shopWeb: web, shopLib: lib} {
		if _, err := db.SaveCopy(ctx, "201", repo, 0, domain.CopySaved{Made: made}); err != nil {
			t.Fatal(err)
		}
	}
	files := []domain.ProposedFile{{Path: "cases/secret-path.md", Text: "body"}, {Path: "map/index.md", Text: "body"}}
	if _, _, err := db.KeepProposal(ctx, domain.KeptProposal{Task: "202", Key: "docs", Text: "Describe the secret case", Files: files}); err != nil {
		t.Fatal(err)
	}
	edit := domain.KeptProposal{Task: "202", Key: "edit", Text: "Ask for a screenshot of each filter state", Spec: &domain.SpecChange{File: check.Spec.File, Base: 1, Text: "name: Regression check\n"}}
	if _, _, err := db.KeepProposal(ctx, edit); err != nil {
		t.Fatal(err)
	}
	for id, u := range map[domain.TaskID]domain.Usage{"201": {Steps: 12, Tokens: 34_000}, "202": {Steps: 5, Tokens: 8_000}} {
		if err := db.KeepUsage(ctx, id, u); err != nil {
			t.Fatal(err)
		}
	}
	startTryOf(t, r, domain.TryTask{Task: "201", Arm: "cand", Case: "example-org/shop-web"}, domain.TryTask{Task: "203", Arm: "base", Case: "example-org/shop-web"})
	return r
}

// A reader who sees every repository gets the arm on the page of its first task: the way back to the Try and the case, a
// row for the task and an indented one for the task it started, each repository of the copies with its branch, the pull
// requests through the task, and the kept proposal.
func TestTheTryTabOfTheFirstTaskOfAnArmShowsItsTasksWhatItMadeAndItsProposals(t *testing.T) {
	t.Parallel()
	r := armDetailRig(t)
	page := r.as(libWriter).call(get("", "/tasks/201/try"))
	page.has(t, http.StatusOK, `href="/tries/1"`, "cand of example-org/shop-web", `id="arm-tasks"`, `id="arm-made"`, `id="arm-proposals"`,
		`href="/tasks/201"`, `href="/tasks/202"`,
		"example-org/shop-web", "deps/a", "Bump lodash in the shop", "example-org/shop-lib", "deps/c", "Rewrite the lib secretly",
		`href="/tasks/201/shadow/example-org/shop-web/pulls/91"`, `href="/tasks/201/shadow/example-org/shop-lib/pulls/7"`,
		"Change of 2 files", "Describe the secret case", "cases/secret-path.md, map/index.md")
	page.lacks(t, "No access")
	armTasksAre(t, page.body)
	armEditIsOfTheSavedTask(t, page.body)
}

// panelOf is the section of body with the id, up to its end.
func panelOf(t *testing.T, body, id string) string {
	t.Helper()
	_, panel, ok := strings.Cut(body, `id="`+id+`"`)
	if !ok {
		t.Fatalf("the page has no panel %q", id)
	}
	panel, _, _ = strings.Cut(panel, "</section>")
	return panel
}

// armEditIsOfTheSavedTask checks the Proposals panel of body: the edit of Regression check reads "Edit of saved task" and
// links the saved task by its name, at the address of its file, and the slug of the file is not the text of the link.
func armEditIsOfTheSavedTask(t *testing.T, body string) {
	t.Helper()
	panel := panelOf(t, body, "arm-proposals")
	if !strings.Contains(panel, "Edit of saved task") {
		t.Errorf("the Proposals panel has no row \"Edit of saved task\":\n%s", panel)
	}
	if !strings.Contains(panel, `href="/task-specs/regression-check">Regression check</a>`) {
		t.Errorf("the Proposals panel has no link of text Regression check to /task-specs/regression-check:\n%s", panel)
	}
	if strings.Contains(panel, ">regression-check<") {
		t.Errorf("the Proposals panel shows the slug regression-check as text:\n%s", panel)
	}
}

// armTasksAre checks the Tasks panel of body: a row for 201 at the top and, after it, one for 202 under it, each with the
// steps and tokens it spent, and in the head the count of tasks and the sum of both.
func armTasksAre(t *testing.T, body string) {
	t.Helper()
	panel := panelOf(t, body, "arm-tasks")
	i201, i202 := strings.Index(panel, `href="/tasks/201"`), strings.Index(panel, `href="/tasks/202"`)
	if i201 < 0 || i202 < i201 {
		t.Errorf("the rows of tasks 201 and 202 are at %d and %d, want 201 first:\n%s", i201, i202, panel)
	}
	if row := armRowOf(panel, "/tasks/202"); !strings.Contains(row, "↳") {
		t.Errorf("the row of 202 is %q, want it indented under 201", row)
	}
	if row := armRowOf(panel, "/tasks/201"); strings.Contains(row, "↳") {
		t.Errorf("the row of 201 is %q, want it at the top", row)
	}
	for id, cost := range map[string]string{"201": "12 steps · 34k", "202": "5 steps · 8k"} {
		if row := armRowOf(panel, "/tasks/"+id); !strings.Contains(row, ">"+cost+"<") {
			t.Errorf("the row of %s is %q, want the cost %q", id, row, cost)
		}
	}
	if !strings.Contains(panel, ">2 · 17 steps · 42k<") {
		t.Errorf("the head of the Tasks panel lacks the sum \"2 · 17 steps · 42k\":\n%s", panel)
	}
}

// armRowOf is the list item of body that holds the link to href.
func armRowOf(body, href string) string {
	i := strings.Index(body, `href="`+href+`"`)
	if i < 0 {
		return ""
	}
	start := strings.LastIndex(body[:i], "<li")
	end := strings.Index(body[i:], "</li>")
	if start < 0 || end < 0 {
		return ""
	}
	return body[start : i+end]
}

// The arm is the task's arm run, not the task: a task the first one started shows the same arm.
func TestTheTryTabOfATaskStartedByTheFirstShowsTheSameArm(t *testing.T) {
	t.Parallel()
	r := armDetailRig(t)
	b := r.as(libWriter)
	first, second := b.call(get("", "/tasks/201/try")), b.call(get("", "/tasks/202/try"))
	second.has(t, http.StatusOK, `href="/tries/1"`, "cand of example-org/shop-web", "example-org/shop-web", "example-org/shop-lib", "deps/a", "deps/c",
		`href="/tasks/201"`, `href="/tasks/202"`, "Describe the secret case",
		`href="/tasks/202/shadow/example-org/shop-web/pulls/91"`, `href="/tasks/202/shadow/example-org/shop-lib/pulls/7"`)
	armTasksAre(t, second.body)
	for _, want := range []string{"deps/a", "deps/c", "Bump lodash", "Secret lib rewrite"} {
		if strings.Count(first.body, want) != strings.Count(second.body, want) {
			t.Errorf("%q shows %d times on task 201 and %d times on task 202", want, strings.Count(first.body, want), strings.Count(second.body, want))
		}
	}
}

// A repository of the copies the reader does not see keeps its name and its counts, and gives nothing of what is in it.
func TestAReaderWhoDoesNotSeeARepositoryOfTheCopiesGetsItsNameAndCountsAndNoAccess(t *testing.T) {
	t.Parallel()
	r := armDetailRig(t)
	page := r.as(homeWriter).call(get("", "/tasks/201/try"))
	page.has(t, http.StatusOK, "example-org/shop-lib", "1 branch · 2 commits · 1 pull request", "No access", "example-org/shop-web", "deps/a", "Bump lodash in the shop")
	page.lacks(t, "deps/c", "Rewrite the lib secretly", "Second secret change", "Secret lib rewrite", "/pulls/7")
	if n := strings.Count(page.body, "No access"); n != 1 {
		t.Errorf("the page says No access %d times, want once, for shop-lib", n)
	}
}

// shopOnly pushes to shop-web and sees nothing else: not the home. (tryReader pushes to the home, so it sees it.)
var shopOnly = githubtest.User{ID: 1004, Login: "ola", Name: "Ola Example", Repositories: []string{"example-org/shop-web"}}

// A reader who does not see the home sees the title of a proposal that changes files there, and no more.
func TestAReaderWhoDoesNotSeeTheHomeGetsTheTitleOfItsProposalsAndNoAccess(t *testing.T) {
	t.Parallel()
	r := armDetailRig(t)
	page := r.as(shopOnly).call(get("", "/tasks/201/try"))
	page.has(t, http.StatusOK, "Change of 2 files", "No access")
	page.lacks(t, "Describe the secret case", "cases/secret-path.md", "map/index.md")
	// shopOnly lacks shop-lib too, so the copies say No access as well: the Proposals panel must hold it for the change.
	panel := panelOf(t, page.body, "arm-proposals")
	if n := strings.Count(panel, "No access"); n != 1 {
		t.Errorf("the Proposals panel says No access %d times, want once, for the change of files:\n%s", n, panel)
	}
	armEditIsOfTheSavedTask(t, page.body)
}

// A task no Try measured has no Try tab, and its address of one does not draw a Try pane.
func TestATaskNoTryMeasuredHasNoTryTab(t *testing.T) {
	t.Parallel()
	r := armDetailRig(t)
	b := r.as(homeWriter)
	plain := b.call(get("", "/tasks/301"))
	plain.has(t, http.StatusOK, `data-tab="agent"`)
	plain.lacks(t, `data-tab="try"`, `data-part="try"`)
	page := b.call(get("", "/tasks/301/try"))
	if to := page.header.Get("Location"); page.code != http.StatusSeeOther || to == "" || strings.HasSuffix(to, "/try") {
		t.Errorf("GET /tasks/301/try answers %d to %q, want a redirect to the tab the page opens on", page.code, to)
	}
	page.lacks(t, `data-part="try"`, `id="arm-tasks"`)
	b.call(get("", "/tasks/201")).has(t, http.StatusOK, `href="/tasks/201/try" data-tab="try"`)
}
