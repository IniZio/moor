package proxy

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	shopWeb = domain.Repo{Host: "github.com", Path: "example-org/shop-web"}
	shopLib = domain.Repo{Host: "github.com", Path: "example-org/shop-lib"}
)

// grantPolicy is the policy of a task on shop-web whose GitHub rule adds a credential and allows only its own
// repository's reads, with grants on other repositories as given.
func grantPolicy(t *testing.T, grants ...domain.APIGrant) *domain.Policy {
	t.Helper()
	gh := domain.Rule{
		Name: "github-api", Hosts: []domain.HostPort{{Host: "api.github.com", Port: 443}}, Credential: "github",
		Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET /repos/{repo}/**")}},
	}
	git := domain.Rule{
		Name: "github-git", Hosts: []domain.HostPort{{Host: "github.com", Port: 443}}, Credential: "github",
		Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET|POST /{repo}.git/**")}},
	}
	return &domain.Policy{Repo: shopWeb, Rules: []domain.Rule{gh, git}, APIGrants: grants}
}

func TestDecideOpensAGrantedRepositorysAPIPathsForTheWordsOfItsGrant(t *testing.T) {
	read := domain.APIGrant{Repo: shopLib, Actions: []domain.ForgeAction{domain.ForgeRead}}
	pr := domain.APIGrant{Repo: shopLib, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}
	push := domain.APIGrant{Repo: shopLib, Actions: []domain.ForgeAction{domain.ForgePush}}
	none := domain.APIGrant{Repo: shopLib}
	cases := []struct {
		name   string
		grants []domain.APIGrant
		host   string
		method domain.Method
		path   string
		bound  string
		reason domain.DenyReason
	}{
		{"read lets a GET of the repository through", []domain.APIGrant{read}, "api.github.com", "GET", "/repos/example-org/shop-lib/contents/README.md", "example-org/shop-lib", ""},
		{"names compare without case", []domain.APIGrant{read}, "api.github.com", "GET", "/repos/Example-Org/Shop-Lib/issues/3", "example-org/shop-lib", ""},
		{"read refuses a POST", []domain.APIGrant{read}, "api.github.com", "POST", "/repos/example-org/shop-lib/pulls", "", domain.DenyRequest},
		{"read refuses a PATCH", []domain.APIGrant{read}, "api.github.com", "PATCH", "/repos/example-org/shop-lib/issues/3", "", domain.DenyRequest},
		{"read refuses a third repository", []domain.APIGrant{read}, "api.github.com", "GET", "/repos/example-org/ui-kit/contents/x", "", domain.DenyRequest},
		{"read refuses a repository whose name only starts the same", []domain.APIGrant{read}, "api.github.com", "GET", "/repos/example-org/shop-lib-old/contents/x", "", domain.DenyRequest},
		{"no grant opens nothing", nil, "api.github.com", "GET", "/repos/example-org/shop-lib/contents/README.md", "", domain.DenyRequest},
		{"a grant of nothing opens nothing", []domain.APIGrant{none}, "api.github.com", "GET", "/repos/example-org/shop-lib/contents/README.md", "", domain.DenyRequest},
		{"push opens no API path", []domain.APIGrant{push}, "api.github.com", "GET", "/repos/example-org/shop-lib/contents/README.md", "", domain.DenyRequest},
		{"pull_request opens the pulls path to POST", []domain.APIGrant{pr}, "api.github.com", "POST", "/repos/example-org/shop-lib/pulls", "example-org/shop-lib", ""},
		{"pull_request opens no other POST", []domain.APIGrant{pr}, "api.github.com", "POST", "/repos/example-org/shop-lib/issues", "", domain.DenyRequest},
		{"no word lets a merge through", []domain.APIGrant{pr}, "api.github.com", "PUT", "/repos/example-org/shop-lib/pulls/9/merge", "", domain.DenyMerge},
		{"a path that folds is refused", []domain.APIGrant{read}, "api.github.com", "GET", "/repos/example-org/shop-lib/../ui-kit/x", "", domain.DenyRequest},
		{"only GitHub's API host is opened", []domain.APIGrant{read}, "github.com", "GET", "/repos/example-org/shop-lib/contents/x", "", domain.DenyRequest},
		{"the own repository opens by the same table", []domain.APIGrant{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}}}, "api.github.com", "POST", "/repos/example-org/shop-web/pulls", "example-org/shop-web", ""},
		{"the own repository opens no POST its words lack", []domain.APIGrant{{Repo: shopWeb, Actions: []domain.ForgeAction{domain.ForgeRead}}}, "api.github.com", "POST", "/repos/example-org/shop-web/pulls", "", domain.DenyRequest},
		{"the own repository keeps its rule's paths", nil, "api.github.com", "GET", "/repos/example-org/shop-web/contents/x", "", ""},
	}
	for _, c := range cases {
		v := decide(grantPolicy(t, c.grants...), c.host, 443, c.method, c.path)
		if !judgedAs(v, c.bound, c.reason) {
			t.Errorf("%s: %s %s got %+v, want bound %q and refusal %q", c.name, c.method, c.path, v, c.bound, c.reason)
		}
	}
}

// judgedAs is true for a request passed and bound to bound, when reason is empty, and else for one refused for reason.
func judgedAs(v verdict, bound string, reason domain.DenyReason) bool {
	if reason != "" {
		return v.pass == nil && v.reason == reason
	}
	return v.pass != nil && (bound == "" || v.bound == bound)
}

func TestAGrantOpensNothingWhereNoRuleAddsACredential(t *testing.T) {
	pol := grantPolicy(t, domain.APIGrant{Repo: shopLib, Actions: []domain.ForgeAction{domain.ForgeRead}})
	pol.Rules[0].Credential = ""
	if v := decide(pol, "api.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass != nil || v.reason != domain.DenyRequest {
		t.Errorf("got %+v, want refused: a rule that adds no GitHub credential gives the repository's grant nothing to open", v)
	}
}
