package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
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

func newWarmRig(t *testing.T, files map[string]string, allow ...string) *warmRig {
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
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withHome(writeHome(t, files)))
	p.do(put("Mia", 0, appDoc(fake.URL(), key, allow...))).has(t, http.StatusOK)
	m := enrol(t, p, "host-a")
	m.host.warmOutput = "installed 41 packages\nall set"
	m.run(t, p.addr)
	eventually(t, "the machine linked", func() bool { return p.machines("Mia")[m.id].State == "linked" })
	return &warmRig{replica: p, m: m}
}

func repoRow(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `id="`+id+`"`)
	if start < 0 {
		t.Fatalf("no row for %s in %s", id, body)
	}
	rest := body[start:]
	if end := strings.Index(rest[1:], `class="lrow rrow"`); end >= 0 {
		rest = rest[:end+1]
	}
	return rest
}

func (r *warmRig) shopRow() string {
	r.t.Helper()
	return repoRow(r.t, r.do(hx(get("Mia", "/api/repositories"))).body, "repo-github-com-example-org-shop-web")
}

func (r *warmRig) buildNow(person string) reply {
	return r.do(hx(req{method: http.MethodPost, path: shopBuild, person: person}))
}

func TestTheRepositoriesPageListsEachRepositoryWithItsSetupLineSkillsAndMachinesAndEveryMemberCanBuildNow(t *testing.T) {
	r := newWarmRig(t, map[string]string{
		shopSetupFile: "make setup\n", "repos/github.com/example-org/shop-web/run-locally/SKILL.md": "# run\n",
		"repos/github.com/example-org/docs/setup": "make docs\n",
	})
	page := r.do(get("Mia", "/repositories"))
	page.has(t, http.StatusOK, "<h1>Repositories</h1>", `href="/repositories" aria-current`, "Setup line", "Warm state", `sse-connect="/api/repositories/events?since=`, "A setup line is edited in the team's home")
	page.lacks(t, "https://")
	for _, want := range []string{"example-org/shop-web", `href="/repositories/github.com/example-org/shop-web"`, "make setup", `<span class="num">1</span>`, "host-a", "None yet", "Build now"} {
		if row := repoRow(t, page.body, "repo-github-com-example-org-shop-web"); !strings.Contains(row, want) {
			t.Errorf("the shop row lacks %q: %s", want, row)
		}
	}
	if docs := repoRow(t, page.body, "repo-github-com-example-org-docs"); !strings.Contains(docs, "make docs") || !strings.Contains(docs, `<span class="num">0</span>`) {
		t.Errorf("a repository with only a home folder is not listed with its facts: %s", docs)
	}
	built := r.buildNow("Ken")
	built.has(t, http.StatusOK, "Build queued for example-org/shop-web on host-a.", `id="toast"`)
	if built.header.Get("HX-Trigger") != "repositories-changed" || built.header.Get("HX-Reswap") != "none" {
		t.Errorf("Build now must refresh the rows and leave the page: %v", built.header)
	}
	eventually(t, "the row ready", func() bool {
		return strings.Contains(r.shopRow(), "Ready, built just now from main at 8d1e04f")
	})
}

func TestTheDetailShowsTheLastBuildsOutputAndAFailedRebuildKeepsTheReadyState(t *testing.T) {
	r := newWarmRig(t, map[string]string{shopSetupFile: "make setup\n"})
	r.buildNow("Mia").has(t, http.StatusOK)
	eventually(t, "the first build ready", func() bool { return strings.Contains(r.shopRow(), "Ready, built") })
	detail := r.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	detail.has(t, http.StatusOK, "<h1>example-org/shop-web</h1>", "make setup", "Read at home commit", "edited in the team's home, in", shopSetupFile,
		"host-a", "installed 41 packages", "all set", "Last build ready", "image 1.5 GB", `class="log"`, `<span class="ln">1</span>installed 41 packages`)
	r.m.host.warmsFail("set up with make setup: boom; make: *** [setup] Error 2\nstep one\nboom\nmake: *** [setup] Error 2")
	time.Sleep(1100 * time.Millisecond)
	r.buildNow("Ken").has(t, http.StatusOK, "Build queued")
	eventually(t, "the failure shown beside the ready state", func() bool {
		return strings.Contains(r.shopRow(), "A newer build failed just now: build the warm state of github.com/example-org/shop-web: set up with make setup: boom")
	})
	row := r.shopRow()
	if !strings.Contains(row, "Ready, built") {
		t.Errorf("a failed rebuild dropped the ready state: %s", row)
	}
	after := r.do(get("Mia", "/repositories/github.com/example-org/shop-web"))
	after.has(t, http.StatusOK, "Last build failed", `<details id="build-0" open>`, "step one", "make: *** [setup] Error 2")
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
	r := newWarmRig(t, map[string]string{shopSetupFile: "make setup\n", "repos/github.com/example-org/docs/setup": "make docs\n"}, "example-org/api")
	build := func(path string) reply {
		return r.do(hx(req{method: http.MethodPost, path: "/api/repositories/" + path + "/build", person: "Mia"}))
	}
	build("github.com/example-org/api").has(t, http.StatusConflict,
		"example-org/api has no setup line. Add one in the team&#39;s home, in repos/github.com/example-org/api/setup, first.")
	build("github.com/example-org/docs").has(t, http.StatusConflict, "example-org/docs is not a repository the app is installed on. An organisation owner can add it by installing the app there.")
	build("github.com/example-org/nothing").has(t, http.StatusNotFound)
	r.do(get("Mia", "/repositories/github.com/example-org/nothing")).has(t, http.StatusNotFound)
	r.do(get("Mia", "/api/repositories/github.com/example-org/nothing")).has(t, http.StatusNotFound)
	r.do(req{method: http.MethodPost, path: shopBuild}).has(t, http.StatusUnauthorized)
	r.do(get("", "/api/repositories")).has(t, http.StatusUnauthorized)
	r.m.stop()
	eventually(t, "the machine offline", func() bool { return r.machines("Mia")[r.m.id].State == "offline" })
	r.do(req{method: http.MethodPost, path: shopBuild, person: "Mia"}).has(t, http.StatusConflict, "No machine is online to build on.")
	if rows := r.do(hx(get("Mia", "/api/repositories"))).body; !strings.Contains(rows, "offline") {
		t.Errorf("an offline machine is not marked: %s", rows)
	}
}

func TestTheRepositoryStreamTellsOfABuildAndOfNothingElse(t *testing.T) {
	r := newWarmRig(t, map[string]string{shopSetupFile: "make setup\n"})
	eventually(t, "the home read", func() bool { return strings.Contains(r.shopRow(), "make setup") })
	page := r.do(get("Mia", "/repositories"))
	stamp := between(t, page.body, `sse-connect="/api/repositories/events?since=`, `"`)
	page.has(t, http.StatusOK, `hx-trigger="sse:repositories, repositories-changed from:body"`, `hx-get="/api/repositories"`)
	changes := streamOf(t, r.handler, "/api/repositories/events?since="+stamp, nil)
	quiet(t, changes, 1500*time.Millisecond)
	r.buildNow("Mia").has(t, http.StatusOK)
	if f := next(t, changes); f.typ != "repositories" || f.data == "" || f.data == stamp {
		t.Errorf("repositories event = %+v, stamp was %q", f, stamp)
	}
}
