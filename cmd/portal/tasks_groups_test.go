package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestTheTaskListGroupsByRepositoryByStateOrNotAtAllAndTheQueryKeepsTheChoice(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	docs := seeded("2", 2, domain.Running, "Ken")
	docs.Repo = domain.Repo{Host: shopWeb.Host, Path: "example-org/docs-site"}
	a.seed(seeded("1", 1, domain.Done, "Mia"), docs, seeded("3", 3, domain.Failed, "Mia"))

	byRepo := a.do(get("Mia", "/tasks"))
	byRepo.has(t, http.StatusOK, `id="g-example-org/shop-web"`, `id="g-example-org/docs-site"`, "2 tasks", "1 working · 1 task", `aria-checked="true" href="/tasks"`)
	byRepo.lacks(t, `class="mo-task-repo"`, `name="group"`)
	if got := strings.Join(idsOf(byRepo), " "); got != "3 1 2" {
		t.Errorf("by repository the groups run by their newest task and the rows keep their order: %s", got)
	}

	byState := a.do(get("Mia", "/tasks?group=state"))
	byState.has(t, http.StatusOK, `id="g-working"`, `id="g-ended"`, `class="mo-task-repo"`, `name="group" value="state"`, `class="os-group-header-note">1</span>`)
	byState.lacks(t, `id="g-needs"`)
	if got := strings.Join(idsOf(byState), " "); got != "2 3 1" {
		t.Errorf("by state the groups keep their fixed order: %s", got)
	}

	flat := a.do(get("Mia", "/tasks?group=none"))
	flat.has(t, http.StatusOK, `class="mo-task-repo"`, `name="group" value="none"`)
	flat.lacks(t, `os-group-header`)
	if got := strings.Join(idsOf(flat), " "); got != "3 2 1" {
		t.Errorf("with no groups the rows run newest first: %s", got)
	}
	a.do(get("Mia", "/tasks?group=nope")).has(t, http.StatusOK, `id="g-example-org/shop-web"`)
}

func TestTheTaskListIsOnePackageTableWhoseGroupsAreHeadRowsAndWhoseRowsOpenWhole(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	a.seed(seeded("1", 1, domain.Done, "Mia"), seeded("2", 2, domain.Running, "Ken"))
	r := a.do(get("Mia", "/tasks"))
	r.has(t, http.StatusOK, `<table class="os-table" data-rows="lined" data-density="compact" data-phone="list" aria-label="Tasks"`, `<col data-hide="below-1200" width="88">`, `<thead class="os-visually-hidden">`,
		`<tr class="os-group-header-row" data-sticky>`, `data-collapsible="false" data-surface="plain"`, `class="os-group-header-note"`,
		`<span class="os-table-title" data-strong data-covers="row" data-labels="inline"><a class="os-table-title-text" href="/tasks/1"`, `<tr id="row-1" data-row data-interactive`)
	r.lacks(t, `data-sticky-head`, `mo-task-list`, `mo-group-head`)
}

func TestAGroupedListLoadsMoreByDrawingItAgainWithAPageMore(t *testing.T) {
	t.Parallel()
	a := newApp(t).withRepos()
	seedMany(a, 120)
	first := a.do(get("Mia", "/tasks"))
	query := olderOf(first)
	if !strings.Contains(query, "limit=100") || strings.Contains(query, "before=") {
		t.Fatalf("the Older tasks query of a grouped list asks for the rows held and a page more: %q", query)
	}
	first.has(t, http.StatusOK, `hx-target="#rows"`, `hx-swap="innerHTML"`)
	second := a.do(hx(get("Mia", "/api/tasks?"+query)))
	if got := idsOf(second); len(got) != 100 || got[0] != "120" {
		t.Fatalf("the second draw holds %d rows from %v", len(got), got[:1])
	}
	second.has(t, http.StatusOK, "120 tasks", `id="g-example-org/shop-web"`)
	third := a.do(hx(get("Mia", "/api/tasks?"+olderOf(second))))
	if got := idsOf(third); len(got) != 120 || olderOf(third) != "" {
		t.Errorf("the third draw holds %d rows and older %q, want all 120 and none", len(got), olderOf(third))
	}
}
