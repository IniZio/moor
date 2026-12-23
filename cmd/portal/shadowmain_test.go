package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// A Try's page lists a branch an arm pushed to its default branch the way it lists any other branch: by its name,
// with the subjects of the commits the arm pushed there.
func TestATryPageListsAPushToTheDefaultBranchWithItsSubjects(t *testing.T) {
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
	made := domain.ShadowMade{Branches: []domain.ShadowBranch{
		{Name: "main", SHA: "c0ffee", Subjects: []string{"Bump lodash to 4.17.21", "Pin the lock file"}},
		{Name: "deps/react", SHA: "def", Subjects: []string{"Bump react"}},
	}}
	if _, err := r.app.store().SaveCopy(context.Background(), byArm["cand"].ID, shopWeb, 0, domain.CopySaved{Made: made}); err != nil {
		t.Fatal(err)
	}
	mia.call(get("", "/tries/1")).has(t, http.StatusOK, "What each arm would have created",
		"main</p>", "<li>Bump lodash to 4.17.21</li>", "<li>Pin the lock file</li>", "deps/react</p>", "<li>Bump react</li>")
}
