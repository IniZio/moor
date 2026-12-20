package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

const (
	shopRowID = `id="repo-github-com-example-org-shop-web"`
	shopBuild = "/api/repositories/github.com/example-org/shop-web/build"
	shopHead  = "8d1e04f5c3a2b1d0e9f8a7b6c5d4e3f2a1b0c9d8"
)

// warmRig is a portal with the fake GitHub behind its App, a home, and one machine linked whose host builds warm states.
type warmRig struct {
	*replica
	m *machineRig
}

func newWarmRig(t *testing.T, files map[string]string, specs map[domain.Repo]string, allow ...string) *warmRig {
	t.Helper()
	return newWarmRigWith(t, func(*config) {}, files, specs, allow...)
}

func newWarmRigWith(t *testing.T, opt func(*config), files map[string]string, specs map[domain.Repo]string, allow ...string) *warmRig {
	t.Helper()
	fake := githubtest.NewForTest(t)
	for _, repo := range append([]string{"example-org/shop-web"}, allow...) {
		fake.SetTree(repo, githubtest.Tree{Commit: shopHead, Files: map[string]string{"package-lock.json": "b1"}})
	}
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, append([]string{"example-org/shop-web"}, allow...)...)
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withHome(writeHome(t, files)), opt)
	p.setApp(key)
	p.do(put("Mia", 0, appDoc(fake.URL()))).has(t, http.StatusOK)
	saveSpecs(t, p, specs)
	m := enrol(t, p, "host-a")
	m.host.warmOutput = "installed 41 packages\nall set"
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	_, db := p.tasks()
	eventually(t, "the runner's layout noted, which a build waits for", func() bool {
		ms, err := db.Machines(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range ms {
			if _, laid := x.Layout.Layout(); string(x.ID) == m.id && laid {
				return true
			}
		}
		return false
	})
	return &warmRig{replica: p, m: m}
}

func repoRow(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `id="`+id+`"`)
	if start < 0 {
		t.Fatalf("no row for %s in %s", id, body)
	}
	rest := body[start:]
	if end := strings.Index(rest[1:], `<div id="repo-`); end >= 0 {
		rest = rest[:end+1]
	}
	return rest
}

func (r *warmRig) shopRow() string {
	r.t.Helper()
	return r.do(hx(get("Mia", "/api/repositories/github.com/example-org/shop-web"))).body
}

func (r *warmRig) buildNow(person string) reply {
	return r.do(hx(req{method: http.MethodPost, path: shopBuild, person: person}))
}

var docsRepo = domain.Repo{Host: "github.com", Path: "example-org/docs"}

func TestTheRepositoriesPageListsEachRepositoryWithItsSetupCommandAndMachinesAndEveryMemberCanPrepareNow(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, map[string]string{
		"repos/github.com/example-org/shop-web/run-locally/SKILL.md": "# run\n", "repos/github.com/example-org/docs/audit/SKILL.md": "# audit\n",
	}, map[domain.Repo]string{shopWeb: "setup: make setup\n", docsRepo: "setup: make docs\n"})
	page := r.do(get("Mia", "/repositories"))
	page.has(t, http.StatusOK, `sse-connect="/api/repositories/events?since=`, "2 added")
	page.lacks(t, "Skills", "Warm state", "Setup line", "Build now")
	for _, want := range []string{"example-org/shop-web", `href="/repositories/github.com/example-org/shop-web"`, "make setup", "Prepare", "Remove from moor"} {
		if row := repoRow(t, page.body, "repo-github-com-example-org-shop-web"); !strings.Contains(row, want) {
			t.Errorf("the shop row lacks %q: %s", want, row)
		}
	}
	if body := r.shopRow(); !strings.Contains(body, "host-a") || !strings.Contains(body, ">None yet<") {
		t.Errorf("the shop page does not list its machine and that it has no build yet: %s", body)
	}
	if docs := repoRow(t, page.body, "repo-github-com-example-org-docs"); !strings.Contains(docs, "make docs") {
		t.Errorf("a repository with only a home folder is not listed with its setup command: %s", docs)
	}
	built := r.buildNow("Ken")
	built.has(t, http.StatusOK, "Preparing on host-a.", `id="notes"`)
	if built.header.Get("HX-Trigger") != "repositories-changed" || built.header.Get("HX-Reswap") != "none" {
		t.Errorf("Build now must refresh the rows and leave the page: %v", built.header)
	}
	eventually(t, "the row ready", func() bool {
		row := r.shopRow()
		return strings.Contains(row, `data-kind="done"`) && strings.Contains(row, "main <span class=\"mo-sv-muted\">@ 8d1e04f")
	})
}

func TestTheDetailShowsTheLastBuildsOutputAndAFailedRebuildKeepsTheReadyState(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.buildNow("Mia").has(t, http.StatusOK)
	eventually(t, "the first build ready", func() bool { return strings.Contains(r.shopRow(), `data-kind="done"`) })
	detail := r.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	detail.has(t, http.StatusOK, ">example-org/shop-web</h1>", "make setup", "Prepare now", `href="/repositories/github.com/example-org/shop-web/spec"`, `aria-selected="true">Boxes`,
		"host-a", ">Ready<", "installed 41 packages", `role="log"`, `aria-expanded="false"`)
	detail.lacks(t, "Skills", "Read at home commit", "Build now", "Repository spec", "data-open")
	r.m.host.warmsFail("set up with make setup: boom; make: *** [setup] Error 2\nstep one\nboom\nmake: *** [setup] Error 2")
	time.Sleep(1100 * time.Millisecond)
	r.buildNow("Ken").has(t, http.StatusOK, "Preparing on host-a.")
	eventually(t, "the failure shown beside the ready state", func() bool {
		return strings.Contains(r.shopRow(), "A newer build failed just now: build the warm state of github.com/example-org/shop-web: set up with make setup: boom")
	})
	row := r.shopRow()
	if !strings.Contains(row, ">Ready<") {
		t.Errorf("a failed rebuild dropped the ready state: %s", row)
	}
	after := r.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	after.has(t, http.StatusOK, "data-open", `aria-expanded="true"`, "step one", "make: *** [setup] Error 2")
	var got struct {
		Repository struct {
			Machines []struct {
				Warm  string                         `json:"warm"`
				Ready struct{ State, Branch string } `json:"ready"`
				Last  struct {
					State, Failure, Output string
					ImageBytes             int64 `json:"image_bytes"`
				} `json:"last"`
			} `json:"machines"`
		} `json:"repository"`
	}
	one := r.do(get("Mia", "/api/repositories/github.com/example-org/shop-web"))
	one.has(t, http.StatusOK)
	if err := json.Unmarshal([]byte(one.body), &got); err != nil || len(got.Repository.Machines) != 1 {
		t.Fatalf("the JSON %v: %s", err, one.body)
	}
	m := got.Repository.Machines[0]
	if m.Ready.State != "ready" || m.Ready.Branch != "main" || m.Last.State != "failed" || !strings.Contains(m.Last.Output, "step one\nboom") || !strings.Contains(m.Warm, "Ready, built") {
		t.Errorf("machine JSON = %+v", m)
	}
	list := r.do(get("Mia", "/api/repositories"))
	list.has(t, http.StatusOK, `"repositories":[`, `"repository":"github.com/example-org/shop-web"`, `"setup":"make setup"`)
	list.lacks(t, "step one")
}

func TestBuildNowRefusesInPlainWordsAndAnUnknownRepositoryIsNotFound(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, map[string]string{"repos/github.com/example-org/docs/audit/SKILL.md": "# audit\n"}, map[domain.Repo]string{shopWeb: "setup: make setup\n", docsRepo: "setup: make docs\n"}, "example-org/api")
	build := func(path string) reply {
		return r.do(hx(req{method: http.MethodPost, path: "/api/repositories/" + path + "/build", person: "Mia"}))
	}
	build("github.com/example-org/api").has(t, http.StatusConflict,
		"example-org/api has no setup command. Add one in this repository&#39;s settings first.")
	build("github.com/example-org/docs").has(t, http.StatusConflict, "example-org/docs is not a repository the app is installed on. An organisation owner can add it by installing the app there.")
	build("github.com/example-org/nothing").has(t, http.StatusNotFound)
	r.do(get("Mia", "/repositories/github.com/example-org/nothing")).has(t, http.StatusNotFound)
	r.do(get("Mia", "/api/repositories/github.com/example-org/nothing")).has(t, http.StatusNotFound)
	r.do(req{method: http.MethodPost, path: shopBuild}).has(t, http.StatusUnauthorized)
	r.do(get("", "/api/repositories")).has(t, http.StatusUnauthorized)
	r.m.stop()
	eventually(t, "the machine offline", func() bool { return r.machines("Mia")[r.m.id].State == "offline" })
	r.do(req{method: http.MethodPost, path: shopBuild, person: "Mia"}).has(t, http.StatusConflict, "No machine is online to build on.")
	if body := r.shopRow(); !strings.Contains(body, "offline") {
		t.Errorf("an offline machine is not marked: %s", body)
	}
}

func TestTheRepositoryStreamTellsOfABuildAndOfNothingElse(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	eventually(t, "the home read", func() bool { return strings.Contains(r.shopRow(), "make setup") })
	page := r.do(get("Mia", "/repositories"))
	stamp := between(t, page.body, `sse-connect="/api/repositories/events?since=`, `"`)
	page.has(t, http.StatusOK, `hx-trigger="sse:repositories[!rowsBusy()], repositories-changed from:body"`, `hx-get="/api/repositories"`)
	changes := streamOf(t, r.handler, "/api/repositories/events?since="+stamp, nil)
	quiet(t, changes, 1500*time.Millisecond)
	r.buildNow("Mia").has(t, http.StatusOK)
	if f := next(t, changes); f.typ != "repositories" || f.data == "" || f.data == stamp {
		t.Errorf("repositories event = %+v, stamp was %q", f, stamp)
	}
}

func TestAnEmptyRepositoriesPageSaysHowToAddOne(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, nil, nil)
	page := r.do(get("Mia", "/repositories"))
	page.has(t, http.StatusOK, "No repository is added yet.", `commandfor="addrepo"`)
	page.lacks(t, ">Prepared<", "had a task yet")
}

// add gives each repository its own settings, as Add repository does, so the list shows it.
func (r *reachRig) add(repos ...domain.Repo) {
	r.t.Helper()
	for _, repo := range repos {
		if _, err := r.store().SaveRepoSpec(r.t.Context(), domain.RepoSpecWrite{Repo: repo, Text: "setup: make setup\n", By: "mia", At: time.Now()}); err != nil {
			r.t.Fatal(err)
		}
	}
}

func TestRepositoriesSaysPushOrReadOnlyPerRowAndHasNoSkillsColumn(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a, b := r.as(ana), r.as(ben)
	const shop, docsID = "repo-github-com-example-org-shop-web", "repo-github-com-example-org-docs-site"
	r.add(shopWeb, docs)
	const readOnly = "Read only</span>"
	bens := b.call(get("", "/repositories"))
	bens.has(t, http.StatusOK, readBen)
	bens.lacks(t, "Skills")
	if row := repoRow(t, bens.body, shop); !strings.Contains(row, readOnly) {
		t.Errorf("a repository Ben may only read does not say read only: %s", row)
	}
	if row, _, _ := strings.Cut(repoRow(t, bens.body, docsID), "</tr>"); strings.Contains(row, readOnly) {
		t.Errorf("a repository Ben may push to does not say push: %s", row)
	}
	anas := a.call(hx(get("", "/api/repositories")))
	anas.has(t, http.StatusOK)
	if row := repoRow(t, anas.body, shop); strings.Contains(row, readOnly) {
		t.Errorf("the refreshed row of a repository Ana may push to does not say push: %s", row)
	}
}

func TestRepositoriesListsOnlyTheAddedOnesAndARepositoryUsedByTasksAloneCanBeAdded(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, map[string]string{"repos/github.com/example-org/docs/audit/SKILL.md": "# audit\n"}, map[domain.Repo]string{shopWeb: "setup: make setup\n", docsRepo: "setup: make docs\n"}, "example-org/api")
	const apiRow = `id="repo-github-com-example-org-api"`
	page := r.do(get("Mia", "/repositories"))
	page.has(t, http.StatusOK, "example-org/shop-web", "example-org/docs", "2 added · 1 more the GitHub App can reach", `aria-label="Add github.com/example-org/api"`)
	r.do(startJSON("Mia", "example-org/api", "go")).has(t, http.StatusCreated)
	r.do(get("Mia", "/repositories")).lacks(t, apiRow)
	r.do(get("Mia", "/api/repositories/addable")).has(t, http.StatusOK, `"repository":"github.com/example-org/api"`)
	r.do(hx(req{method: http.MethodPost, path: "/api/repositories/github.com/example-org/api", person: "Mia"})).has(t, http.StatusOK, "Added example-org/api.")
	if row := r.do(hx(get("Mia", "/api/repositories"))).body; !strings.Contains(row, apiRow) {
		t.Errorf("the refreshed rows lack the repository just added: %s", row)
	}
	r.do(hx(get("Mia", "/api/repositories/addable"))).lacks(t, "example-org/api")
}

func TestASettingsSectionCountsTheRepositoriesWhoseBoxFailedAndTheRowOpensItsOutput(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, nil, map[domain.Repo]string{shopWeb: "setup: make setup\n"})
	r.do(get("Mia", "/settings")).lacks(t, "failed</span>")
	r.m.host.warmsFail("set up with make setup: boom\nstep one\nmake: *** [setup] Error 2")
	r.buildNow("Mia").has(t, http.StatusOK)
	eventually(t, "the build failed", func() bool {
		return strings.Contains(r.shopRow(), `>Failed</span><span class="mo-st-box-line mo-st-why">: `)
	})
	r.do(get("Mia", "/settings")).has(t, http.StatusOK, `<span id="setnote-repositories" class="os-sidebar-count"><span class="mo-st-bad">1 failed</span>`)
	list := r.do(get("Mia", "/repositories"))
	list.has(t, http.StatusOK, "Failed on host-a: ")
	page := r.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	page.has(t, http.StatusOK, `data-open`, "step one", `aria-expanded="true"`, "Remove from moor")
}
