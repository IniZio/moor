package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

var (
	copyHome  = domain.Repo{Host: "github.com", Path: "example-org/home"}
	copyDocs  = domain.Repo{Host: "github.com", Path: "example-org/docs"}
	copyNotes = domain.Repo{Host: "github.com", Path: "example-org/notes"}
	copyTools = domain.Repo{Host: "gitlab.com", Path: "example-org/tools"}
)

// armWithRepos is a task a Try measures on shop-web, pinned to a pull request's head, that names four repositories on
// GitHub and one on another host, each with the grant that the access it should get shows.
func armWithRepos(id string) domain.Task {
	t := measured(id)
	t.Ref, t.Commit = "refs/pull/129/head", "4f0c2d1"
	t.Repos = []domain.TaskRepo{
		{Repo: t.Repo, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}},
		{Repo: copyHome, Actions: []domain.ForgeAction{domain.ForgeRead}, Commit: "9a1b7e3"},
		{Repo: copyDocs, Actions: []domain.ForgeAction{domain.ForgePush}},
		{Repo: copyNotes},
		{Repo: copyTools, Actions: []domain.ForgeAction{domain.ForgePullRequest}},
	}
	return t
}

func withCopies(r req) req {
	r.headers[wire.CopiesHeader] = "1"
	return r
}

func policyOfTask(t *testing.T, a *app, tk tokens, id string, kind domain.ProxyKind, header bool) (reply, wire.Policy) {
	t.Helper()
	r := asProxy(http.MethodGet, "/internal/policy/"+id, tk.mint(domain.TaskID(id), kind), "")
	if header {
		r = withCopies(r)
	}
	got := a.do(r)
	got.has(t, http.StatusOK)
	var p wire.Policy
	if err := json.Unmarshal([]byte(got.body), &p); err != nil {
		t.Fatalf("policy of task %s: %v: %s", id, err, got.body)
	}
	return got, p
}

func TestABoxProxyOfAMeasuredTaskThatSetsTheHeaderGetsItsCopiesAndNoReadOnly(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(armWithRepos("51"))
	got, p := policyOfTask(t, a, tk, "51", domain.BoxProxy, true)
	repo := func(r domain.Repo) wire.Repo { return wire.Repo{Host: string(r.Host), Path: string(r.Path)} }
	want := []wire.PolicyCopy{
		{Repo: repo(shopWeb), Ref: "refs/pull/129/head", Commit: "4f0c2d1", PullRequests: "write"},
		{Repo: repo(copyHome), Commit: "9a1b7e3", PullRequests: "read"},
		{Repo: repo(copyDocs), PullRequests: "read"},
		{Repo: repo(copyNotes)},
	}
	if !reflect.DeepEqual(p.Copies, want) {
		t.Errorf("copies %+v, want %+v", p.Copies, want)
	}
	got.lacks(t, "read_only")
}

func TestTheSameProxyWithoutTheHeaderGetsReadOnlyAndNoCopies(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(armWithRepos("51"))
	got, p := policyOfTask(t, a, tk, "51", domain.BoxProxy, false)
	got.has(t, http.StatusOK, `"read_only":true`)
	got.lacks(t, "copies")
	if len(p.Copies) != 0 {
		t.Errorf("copies %+v without the header", p.Copies)
	}
}

func TestADeskProxyGetsNeitherReadOnlyNorCopiesAndATaskNoTryMeasuresGetsNoCopies(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	plain := seeded("52", 1, domain.Running, "Mia")
	plain.Repos = armWithRepos("52").Repos
	a.seed(armWithRepos("51"), plain)
	for name, c := range map[string]struct {
		id   string
		kind domain.ProxyKind
	}{
		"a desk proxy of a measured task": {"51", domain.DeskProxy},
		"a Box proxy of an unmeasured":    {"52", domain.BoxProxy},
		"a desk proxy of an unmeasured":   {"52", domain.DeskProxy},
	} {
		got, _ := policyOfTask(t, a, tk, c.id, c.kind, true)
		if strings.Contains(got.body, "copies") || strings.Contains(got.body, "read_only") {
			t.Errorf("%s: policy holds copies or read_only: %s", name, got.body)
		}
	}
}
