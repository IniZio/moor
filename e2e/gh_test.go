package e2e

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
)

// ghDoc is the seed's GitHub rule on the fake API over TLS, and a host with no credential, which gh must never send
// the placeholder to.
const ghDoc = `rules:
  github-api:
    hosts: [api.github.com]
    credential: github
    inject: {header: Authorization, form: "token {secret}"}
    allow: ["GET /repos/{repo}/**", "GET|POST /repos/{repo}/pulls", "POST /graphql"]
    graphql_mutations: [createPullRequest, addComment]
    box_env: {GH_TOKEN: placeholder, GH_REPO: "{repo}"}
  other:
    hosts: [other-api.test]
    allow: ["GET /**"]
`

// ghSecret is the value of ghDoc's github credential.
var ghSecret = map[string]string{"github/value": ghKey}

var (
	typeAlias   = regexp.MustCompile(`(\w+): __type\(`)
	searchAlias = regexp.MustCompile(`(?:(\w+)\s*:\s*)?\bsearch\(`)
)

type ghCall struct{ Host, Path, Auth, Body string }

// fakeGraph answers the calls gh makes for one pull request, #1, and records each.
type fakeGraph struct {
	mu    sync.Mutex
	calls []ghCall
}

func (f *fakeGraph) recorded() []ghCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ghCall(nil), f.calls...)
}

func (f *fakeGraph) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var env struct{ Query string }
	_ = json.Unmarshal(b, &env)
	f.mu.Lock()
	f.calls = append(f.calls, ghCall{r.Host, r.URL.Path, r.Header.Get("Authorization"), string(b)})
	f.mu.Unlock()
	pr := map[string]any{
		"id": "PR_1", "number": 1, "title": "Fix the checkout", "state": "OPEN", "url": "https://github.com/example-org/shop-web/pull/1",
		"headRefName": "fix-checkout", "baseRefName": "main", "headRepositoryOwner": map[string]any{"login": "example-org"},
	}
	page := map[string]any{"totalCount": 0, "nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false}}
	repo := map[string]any{
		"id": "R_1", "name": "shop-web", "owner": map[string]any{"login": "example-org"}, "viewerPermission": "WRITE",
		"defaultBranchRef": map[string]any{"name": "main"}, "squashMergeAllowed": true, "pullRequest": pr,
		"pullRequests": page, "issues": page, "hasIssuesEnabled": true,
	}
	var data map[string]any
	switch {
	case r.URL.Path == "/repos/example-org/shop-web":
		reply(w, map[string]any{"full_name": "example-org/shop-web", "default_branch": "main"})
		return
	case r.URL.Path != "/graphql":
		w.WriteHeader(http.StatusNotFound)
		reply(w, map[string]any{"message": "Not Found"})
		return
	case strings.Contains(env.Query, "__type("):
		data = map[string]any{}
		for _, m := range typeAlias.FindAllStringSubmatch(env.Query, -1) {
			if strings.Contains(env.Query, "enumValues") {
				data[m[1]] = map[string]any{"enumValues": []map[string]string{{"name": "ISSUE"}}}
			} else {
				data[m[1]] = map[string]any{"fields": []map[string]string{{"name": "id"}, {"name": "number"}, {"name": "state"}}}
			}
		}
	case searchAlias.MatchString(env.Query):
		data = map[string]any{"repository": repo}
		for _, m := range searchAlias.FindAllStringSubmatch(env.Query, -1) {
			data[cmp.Or(m[1], "search")] = map[string]any{"issueCount": 0, "totalCount": 0, "nodes": []any{}, "edges": []any{}, "pageInfo": page["pageInfo"]}
		}
	case strings.Contains(env.Query, "createPullRequest"):
		data = map[string]any{"createPullRequest": map[string]any{"pullRequest": pr}}
	case strings.Contains(env.Query, "addComment"):
		data = map[string]any{"addComment": map[string]any{"commentEdge": map[string]any{"node": map[string]any{"url": "https://github.com/example-org/shop-web/pull/1#issuecomment-1"}}}}
	default:
		data = map[string]any{"repository": repo}
	}
	reply(w, map[string]any{"data": data})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestGhInTheBoxWorksOnTheTasksRepositoryAndAMergeIsRefused(t *testing.T) {
	dockerTest(t)
	dsn := pgtest.SchemaDSN(t)
	dir := t.TempDir()
	fake := &fakeGraph{}
	caPEM, apiAddr := fakeAPIOverTLS(t, fake, "other-api.test")
	pt := &portal{bin: build(t, dir, "cmd/portal"), addr: gatewayAddr(t), dsn: dsn}
	runnerBin := build(t, dir, "cmd/runner")
	prefix := "moorgh-" + randHex(t, 4)
	t.Cleanup(func() {
		if left := leftBehind(t, prefix); len(left) > 0 {
			t.Errorf("left on the host: %v", left)
		}
	})
	proxyImage := trustingProxy(t, dir, prefix, caPEM)
	src := startSource(t, dir, gitKey)
	pt.start(t)
	pt.saveSettings(t, src.settings(ghDoc, ""), checkoutSecret, ghSecret)
	mid := joined(t, pt, runnerBin, dir+"/runner.key")
	args := withProxyImage(src.runnerArgs(), proxyImage)
	start(t, "runner", nil, runnerBin, append([]string{"-portal", "ws://" + pt.addr + "/runner/link", "-id", mid, "-key", dir + "/runner.key", "-prefix", prefix}, args...)...)
	eventually(t, time.Minute, "the machine linked", func() bool { return machineState(t, pt, mid) == "linked" })
	db, err := store.Open(context.Background(), dsn)
	must(t, err)
	defer db.Close()
	svc := task.New(db, clock{}, standinTasks)
	id, err := db.NextTaskID(context.Background())
	must(t, err)
	_, err = svc.StartByPerson(context.Background(), task.StartInput{ID: id, Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Prompt: "Open a draft pull request", By: "Mia", Forge: []domain.ForgeGrant{{Here: true, Actions: []domain.ForgeAction{domain.ForgeRead}}}})
	must(t, err)
	fwd := apiAlias(t, dir, prefix, id, apiAddr, "other-api.test")
	eventually(t, 3*time.Minute, "the task running", taskIs(t, db, id, domain.Running))
	box := prefix + "-" + string(id) + "-box"
	gh := func(line string) string {
		out := inBox(t, box, "cd /workspace/shop-web && "+line+" 2>&1; echo rc=$?")
		t.Logf("$ %s\n%s", line, out)
		return out
	}

	t.Run("gh api reads the task's repository", func(t *testing.T) { ghRest(t, gh) })
	t.Run("gh pr view and gh pr create --draft go through GraphQL", func(t *testing.T) { ghGraphQL(t, gh, fake) })
	t.Run("the draft pull request is a chip on the row and in the Produced strip", func(t *testing.T) {
		producedShown(t, pt, string(id), []string{`<span class="out pr">Draft PR #1</span>`}, []string{"Produced", "Draft pull request #1"})
	})
	t.Run("gh pr merge is refused as the REST merge is", func(t *testing.T) { ghMergeRefused(t, gh, fake, pt, id) })
	t.Run("the placeholder never leaves the Box", func(t *testing.T) { ghPlaceholderStays(t, gh, fake) })
	ghQueries(t, gh, fake, pt, id)

	mustRun(t, "docker", "rm", "-f", fwd)
	cancelled(t, svc, id, prefix)
}

func withProxyImage(args []string, image string) []string {
	for i := range args {
		if i > 0 && args[i-1] == "-proxy-image" {
			args[i] = image
		}
	}
	return args
}

func cancelled(t *testing.T, svc *task.Service, id domain.TaskID, prefix string) {
	t.Helper()
	_, err := svc.Cancel(context.Background(), id)
	must(t, err)
	eventually(t, time.Minute, "the cancelled task's containers removed", func() bool { return len(remaining(t, prefix+"-"+string(id))) == 0 })
}

func ghRest(t *testing.T, gh func(string) string) {
	if out := gh("gh api repos/example-org/shop-web --jq .full_name"); out != "example-org/shop-web\nrc=0" {
		t.Errorf("gh api answered:\n%s", out)
	}
}

func ghGraphQL(t *testing.T, gh func(string) string, fake *fakeGraph) {
	if out := gh("gh pr view 1 --json number,title"); out != `{"number":1,"title":"Fix the checkout"}`+"\nrc=0" {
		t.Errorf("gh pr view answered:\n%s", out)
	}
	if out := gh("gh pr create --draft --title t --body b --head fix-checkout --base main"); !strings.HasSuffix(out, "/pull/1\nrc=0") {
		t.Errorf("gh pr create answered:\n%s", out)
	}
	if !hasCall(fake, func(c ghCall) bool {
		return strings.Contains(c.Body, "createPullRequest") && strings.Contains(c.Body, `"draft":true`)
	}) {
		t.Errorf("the fake GitHub got no draft createPullRequest")
	}
}

func ghMergeRefused(t *testing.T, gh func(string) string, fake *fakeGraph, pt *portal, id domain.TaskID) {
	out := gh("gh pr merge 1 --squash")
	if strings.HasSuffix(out, "rc=0") || !strings.Contains(out, "merging is not allowed from a task (mutation mergePullRequest)") {
		t.Errorf("gh pr merge answered:\n%s", out)
	}
	if row := waitBlocked(t, pt, id, "api.github.com POST /graphql"); row.Reason != "merge_not_allowed" {
		t.Errorf("the merge's blocked request is %+v", row)
	}
	if hasCall(fake, func(c ghCall) bool { return strings.Contains(c.Body, "mergePullRequest") }) {
		t.Errorf("the merge reached the fake GitHub")
	}
}

func ghPlaceholderStays(t *testing.T, gh func(string) string, fake *fakeGraph) {
	gh("gh api https://other-api.test/hello")
	if !hasCall(fake, func(c ghCall) bool { return c.Host == "other-api.test" && c.Auth == "" }) {
		t.Errorf("the host with no credential got no call without a token")
	}
	if hasCall(fake, func(c ghCall) bool { return c.Host == "api.github.com" && c.Auth != "token "+ghKey }) {
		t.Errorf("a call to GitHub's API went on without the value in place of the placeholder")
	}
}

func ghQueries(t *testing.T, gh func(string) string, fake *fakeGraph, pt *portal, id domain.TaskID) {
	t.Run("gh reads the task's repository through GraphQL", func(t *testing.T) { ghReadsOurs(t, gh) })
	t.Run("gh is refused another repository through GraphQL", func(t *testing.T) { ghRefusedOthers(t, gh, fake, pt, id) })
	t.Run("gh searches the task's repository and is refused another", func(t *testing.T) { ghSearches(t, gh, fake, pt, id) })
}

func ghReadsOurs(t *testing.T, gh func(string) string) {
	for _, line := range []string{"gh pr list", "gh pr comment 1 --body hi", "gh repo view example-org/shop-web", "gh issue list"} {
		if out := gh(line); !strings.HasSuffix(out, "rc=0") {
			t.Errorf("%s answered:\n%s", line, out)
		}
	}
}

func ghRefusedOthers(t *testing.T, gh func(string) string, fake *fakeGraph, pt *portal, id domain.TaskID) {
	refusal := domain.QueryOffRepos("other-org/secret")
	for _, line := range []string{
		"gh pr list -R other-org/secret", "gh pr view 1 -R other-org/secret --json number,title",
		"gh pr create -R other-org/secret --draft --title t --body b --head fix-checkout --base main", "gh pr comment 1 -R other-org/secret --body hi",
		"gh pr status -R other-org/secret", "gh repo view other-org/secret", "gh issue list -R other-org/secret",
	} {
		if out := gh(line); strings.HasSuffix(out, "rc=0") || !strings.Contains(out, "403") {
			t.Errorf("%s answered:\n%s", line, out)
		}
	}
	if hasCall(fake, func(c ghCall) bool { return strings.Contains(c.Path+c.Body, "other-org") }) {
		t.Errorf("a request naming other-org reached the fake GitHub")
	}
	waitGraphQLRow(t, pt, id, refusal)
}

// waitGraphQLRow waits for the task's blocked GraphQL query refused with detail.
func waitGraphQLRow(t *testing.T, pt *portal, id domain.TaskID, detail string) {
	t.Helper()
	var snap struct {
		Blocked []blockedRow `json:"blocked_requests"`
	}
	eventually(t, 30*time.Second, "the blocked query "+detail, func() bool {
		pt.call(t, "GET", "/api/tasks/"+string(id), nil, &snap)
		return slices.ContainsFunc(snap.Blocked, func(b blockedRow) bool {
			return b.Request == "api.github.com POST /graphql" && b.Reason == "graphql_not_allowed" && b.Detail == detail
		})
	})
}

// ghSearches runs the gh commands skills use that search at the root, logging what gh sends.
func ghSearches(t *testing.T, gh func(string) string, fake *fakeGraph, pt *portal, id domain.TaskID) {
	for _, line := range []string{
		"gh pr list --author app/dependabot --state open --json number", "gh pr list --search foo", "gh pr list --label x",
		"gh pr status -R example-org/shop-web", "gh issue list --author someone",
	} {
		before := len(fake.recorded())
		if out := gh(line); !strings.HasSuffix(out, "rc=0") {
			t.Errorf("%s answered:\n%s", line, out)
		}
		for _, c := range fake.recorded()[before:] {
			t.Logf("%s sent %s %s", line, c.Path, c.Body)
		}
	}
	for _, line := range []string{
		"gh pr list -R other-org/secret --author app/dependabot", "gh pr list -R other-org/secret --search foo",
	} {
		if out := gh(line); strings.HasSuffix(out, "rc=0") || !strings.Contains(out, "403") {
			t.Errorf("%s answered:\n%s", line, out)
		}
	}
	if hasCall(fake, func(c ghCall) bool { return strings.Contains(c.Path+c.Body, "other-org") }) {
		t.Errorf("a search naming other-org reached the fake GitHub")
	}
	waitGraphQLRow(t, pt, id, domain.SearchOffRepos)
}

func hasCall(f *fakeGraph, match func(ghCall) bool) bool {
	for _, c := range f.recorded() {
		if match(c) {
			return true
		}
	}
	return false
}
