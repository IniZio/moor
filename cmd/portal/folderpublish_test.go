package main

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
)

// folderReq is the request the publish command makes for a folder: its path and entry in place of a page, under the
// task's token.
func folderReq(id, token string, call map[string]any) req {
	body, _ := json.Marshal(call)
	return req{
		method: http.MethodPost, path: "/internal/tasks/" + id + "/results", json: true, body: string(body),
		headers: map[string]string{"Authorization": "Bearer " + token},
	}
}

// evidenceRig is a replica with a blob store, the GitHub App on a fake GitHub and the team's PR evidence task, which a
// machine runs as a pull request opens.
// folderSummary is the page's summary, a table and a picture the folder holds.
const folderSummary = "| Flow | Result |\n| --- | --- |\n| Home | pass |\n\n![web-home-1](shots/a.png)\n"

type evidenceRig struct {
	*replica
	fake *githubtest.Fake
	m    *machineRig
	id   string
}

func startEvidenceRig(t *testing.T) *evidenceRig {
	t.Helper()
	return evidenceRigOn(t, evidenceSpec, githubtest.NewForTest(t), "", withStore(t))
}

// evidenceRigOn runs spec as the PR evidence task, reaching fake at api, or at its own address when api is empty.
func evidenceRigOn(t *testing.T, spec string, fake *githubtest.Fake, api string, store func(*config)) *evidenceRig {
	t.Helper()
	key, err := githubtest.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	fake.AddInstallation("example-org", false, "example-org/shop-web")
	fake.AddPullRequest(githubtest.PullRequest{Repo: "example-org/shop-web", Number: 90, Title: "Add search to the shop", Author: "ana", SHA: "5f0e2b19c4d7", Branch: "search"})
	home, seed := writeHome(t, map[string]string{"tasks/pr-evidence.yaml": spec}), writeSeed(t, appSeed(cmp.Or(api, fake.URL()), key))
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", store, func(c *config) { c.homeDir, c.seedSettingsFile = home, seed })
	r := &evidenceRig{replica: p, fake: fake, m: enrol(t, p, "host-a")}
	r.m.run(t, p.addr)
	hook := p.do(signed("pull_request", "d-1", prBody("opened", "5f0e2b19c4d7", "example-org/shop-web"), hookSecret))
	hook.has(t, http.StatusAccepted)
	var started hookReply
	if err := json.Unmarshal([]byte(hook.body), &started); err != nil || len(started.Tasks) != 1 {
		t.Fatalf("the delivery started %+v (%v)", started, err)
	}
	r.id = started.Tasks[0]
	_, db := p.tasks()
	eventually(t, "the task running", stateIs(t, db, domain.TaskID(r.id), domain.Running))
	return r
}

// A folder the command publishes is the same version the publish tool makes, so the pictures its summary shows are
// stored on the pull request's repository and the comment draws them.
func TestAFolderPublishedByTheCommandShowsItsPicturesInThePullRequestComment(t *testing.T) {
	t.Parallel()
	r := startEvidenceRig(t)
	r.m.host.Put("/share/report/page.html", "<h1>Run</h1>")
	r.m.host.Put("/share/report/summary.md", folderSummary)
	r.m.host.Put("/share/report/shots/a.png", "PNG one")
	got := r.do(folderReq(r.id, r.taskToken(r.id), map[string]any{
		"path": "/share/report", "entry": "page.html", "line": "pass: 3 passed", "summary": folderSummary, "key": "k1",
	}))
	got.has(t, http.StatusOK)
	_, db := r.tasks()
	eventually(t, "the task done", stateIs(t, db, domain.TaskID(r.id), domain.Done))
	eventually(t, "the comment", func() bool { return len(r.fake.Comments()) == 1 })
	body := r.fake.Comments()[0].Body
	refs := r.fake.Evidence("example-org/shop-web")
	if len(refs) != 1 {
		t.Fatalf("evidence refs %v, want one", refs)
	}
	for ref, c := range refs {
		img := "<img src=\"https://github.com/example-org/shop-web/blob/" + c.SHA + "/shots/a.png?raw=true\""
		if !strings.HasPrefix(ref, "refs/moor/evidence/") || c.Files["shots/a.png"] != "PNG one" || !strings.Contains(body, img) {
			t.Errorf("ref %s holds %+v, and the comment lacks %s:\n%s", ref, c, img, body)
		}
	}
	if strings.Contains(body, "pass: 3 passed") || strings.Contains(body, "](shots/a.png)") {
		t.Errorf("the comment:\n%s", body)
	}
}

func TestAFolderRequestOfTheCommandIsRefusedInPlainWords(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	token := p.taskToken(string(id))
	m.host.Put("/share/shots/home.png", "PNG")
	m.host.Put("/share/two/a.html", "<p>a</p>")
	m.host.Put("/share/two/b.html", "<p>b</p>")
	for name, c := range map[string]struct {
		call map[string]any
		code int
		want string
	}{
		"not the share":   {map[string]any{"path": "/etc", "line": "x"}, http.StatusConflict, "/etc is not below /share"},
		"no entry":        {map[string]any{"path": "/share/shots", "line": "x"}, http.StatusConflict, "/share/shots holds no index.html: name the page to open as entry"},
		"two pages":       {map[string]any{"path": "/share/two", "line": "x"}, http.StatusConflict, "/share/two holds no index.html: name the page to open as entry"},
		"entry missing":   {map[string]any{"path": "/share/two", "line": "x", "entry": "c.html"}, http.StatusConflict, "/share/two holds no c.html"},
		"page and path":   {map[string]any{"path": "/share/two", "page": "<p>x</p>", "line": "x"}, http.StatusBadRequest, "a page or a path"},
		"blank line":      {map[string]any{"path": "/share/two", "entry": "a.html", "line": " "}, http.StatusBadRequest, "one line"},
		"nothing to find": {map[string]any{"path": "/share/none", "line": "x"}, http.StatusConflict, "there is nothing at /share/none on the desk"},
	} {
		res := p.do(folderReq(string(id), token, c.call))
		if res.code != c.code || !strings.Contains(res.body, c.want) {
			t.Errorf("%s: %d %q, want %d with %q", name, res.code, res.body, c.code, c.want)
		}
	}
	p.do(folderReq(string(id), "wrong", map[string]any{"path": "/share/two", "entry": "a.html", "line": "x"})).has(t, http.StatusUnauthorized)
	ok := p.do(folderReq(string(id), token, map[string]any{"path": "/share/two", "entry": "a.html", "line": "x", "key": "k"}))
	ok.has(t, http.StatusOK)
}

func TestAFolderWithOneHtmlFileOpensIt(t *testing.T) {
	t.Parallel()
	p := startReplica(t, pgtest.SchemaDSN(t), "127.0.0.1:0", withStore(t))
	id, m := runningTask(t, p)
	m.host.Put("/share/report/page.html", "<h1>Run</h1>")
	m.host.Put("/share/report/shots/a.png", "PNG")
	res := p.do(folderReq(string(id), string(p.taskToken(string(id))), map[string]any{"path": "/share/report", "line": "ok", "key": "k"}))
	res.has(t, http.StatusOK)
	if got := p.do(get("Mia", "/results/"+string(id)+"/1")); got.code != http.StatusSeeOther || !strings.HasSuffix(got.header.Get("Location"), "/page.html") {
		t.Errorf("version 1 opens %d %s", got.code, got.header.Get("Location"))
	}
}
