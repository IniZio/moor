package proxy

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

var (
	readWord = []domain.ForgeAction{domain.ForgeRead}
	prWords  = []domain.ForgeAction{domain.ForgePush, domain.ForgePullRequest}
	libRead  = domain.APIGrant{Repo: shopLib, Actions: readWord}
)

func apiRule(t *testing.T, name, host, credential string, allow ...string) domain.Rule {
	t.Helper()
	r := domain.Rule{Name: name, Hosts: []domain.HostPort{{Host: domain.HostPattern(host), Port: 443}}, Credential: credential}
	for _, a := range allow {
		r.Allow.Entries = append(r.Allow.Entries, entry(t, a))
	}
	return r
}

// verdictOf is what a caller sees of a verdict: the rule that passes, the repository bound, and the refusal.
func verdictOf(v verdict) string {
	name := "-"
	if v.pass != nil {
		name = v.pass.Name
	}
	return fmt.Sprintf("pass=%s bound=%s reason=%s rule=%s entry=%s", name, v.bound, v.reason, v.rule, v.entry)
}

func TestAGrantAddsTheGitHubAppsCredentialAndNoOther(t *testing.T) {
	pat := apiRule(t, "a-pat", "api.github.com", "pat", "GET /user", "GET /repos/{repo}/**")
	pol := grantPolicy(t, libRead)
	pol.Rules = append([]domain.Rule{pat}, pol.Rules...)
	if v := decide(pol, "api.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass == nil || v.pass.Name != "github-api" || v.bound != "example-org/shop-lib" {
		t.Errorf("behind a PAT rule: %s, want passed by github-api, the rule of the App's credential", verdictOf(v))
	}
	pol.Rules = []domain.Rule{pat}
	if v := decide(pol, "api.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass != nil {
		t.Errorf("with no rule of the App's credential: %s, want refused", verdictOf(v))
	}
}

func TestARepoSpecSecretOnGitHubsAPICarriesNoGrant(t *testing.T) {
	git := grantPolicy(t).Rules[1]
	base := domain.Policy{Repo: shopWeb, Rules: []domain.Rule{git}, Set: map[string]bool{}, APIGrants: []domain.APIGrant{libRead}, Ungranted: domain.Ungranted{Credentials: []string{"github"}}}
	for _, name := range []string{"ghpat", "github"} {
		spec := domain.RepoSpec{Secrets: []domain.Rule{apiRule(t, name, "api.github.com", name, "GET /repos/{repo}/**")}}
		pol := base.WithRepoSpec(spec, 1, []string{name})
		if v := decide(&pol, "api.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass != nil {
			t.Errorf("secret %q: %s, want refused: a repository's own secret never carries a grant", name, verdictOf(v))
		}
	}
}

// TestAGrantOpensOnlyWhatSettingsAndItsRowBothAllow pins the bound on another repository: Settings' {repo} entries
// with that repository put in, and of those only what the grant's row of the table opens.
func TestAGrantOpensOnlyWhatSettingsAndItsRowBothAllow(t *testing.T) {
	initial := []string{"GET /repos/{repo}/**", "GET|POST /repos/{repo}/pulls"}
	narrowed := []string{"GET /repos/{repo}/issues/**"}
	for _, c := range []struct {
		name   string
		allow  []string
		words  []domain.ForgeAction
		method domain.Method
		path   string
		passes bool
	}{
		{"read under the initial entries reads", initial, readWord, "GET", "/repos/example-org/shop-lib/contents/x", true},
		{"read refuses a POST Settings allow", initial, readWord, "POST", "/repos/example-org/shop-lib/pulls", false},
		{"pull_request opens the POST both allow", initial, prWords, "POST", "/repos/example-org/shop-lib/pulls", true},
		{"narrowed Settings refuse a read the row opens", narrowed, prWords, "GET", "/repos/example-org/shop-lib/contents/x", false},
		{"narrowed Settings refuse the POST the row opens", narrowed, prWords, "POST", "/repos/example-org/shop-lib/pulls", false},
		{"narrowed Settings still pass what they list", narrowed, prWords, "GET", "/repos/example-org/shop-lib/issues/3", true},
	} {
		pol := grantPolicy(t, domain.APIGrant{Repo: shopLib, Actions: c.words})
		pol.Rules[0] = apiRule(t, "github-api", "api.github.com", "github", c.allow...)
		v := decide(pol, "api.github.com", 443, c.method, c.path)
		if (v.pass != nil) != c.passes {
			t.Errorf("%s: %s %s got %s, want passes %v", c.name, c.method, c.path, verdictOf(v), c.passes)
		}
	}
}

// initialGitHubAPI is the github-api rule of initial.go, read from its text: its allow and ask entries.
func initialGitHubAPI(t *testing.T) domain.Rule {
	t.Helper()
	text, err := os.ReadFile("../settings/initial.go")
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(string(text), "\n  github-api:\n")
	allow, rest, _ := strings.Cut(block, "\n    ask:\n")
	ask, _, _ := strings.Cut(rest, "\n    graphql_mutations:")
	r := apiRule(t, "github-api", "api.github.com", "github")
	r.Allow.Entries, r.Ask = quotedEntries(t, allow), quotedEntries(t, ask)
	if len(r.Allow.Entries) < 3 || len(r.Ask) == 0 {
		t.Fatalf("read %d allow and %d ask entries from initial.go's github-api, want its list", len(r.Allow.Entries), len(r.Ask))
	}
	return r
}

// quotedEntries are the entries of the YAML list items in text written as - "entry".
func quotedEntries(t *testing.T, text string) []domain.Entry {
	t.Helper()
	var out []domain.Entry
	for _, line := range strings.Split(text, "\n") {
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "- \""); ok {
			out = append(out, entry(t, strings.TrimSuffix(item, "\"")))
		}
	}
	return out
}

var ownPaths = []string{
	"/repos/example-org/shop-web/contents/x", "/repos/example-org/shop-web/pulls", "/repos/example-org/shop-web/pulls/3",
	"/repos/example-org/shop-web/issues/3", "/repos/example-org/shop-web/issues/3/comments", "/repos/example-org/shop-web/labels",
	"/repos/example-org/shop-web/pulls/3/merge", "/repos/Example-Org/Shop-Web/pulls", "/graphql", "/user",
}

// TestTheOwnRepositoryIsJudgedBySettingsAloneWhateverItsGrant proves the own repository's verdicts are what they are
// with no grant at all, as before grants opened API paths, under initial.go's entries and narrowed ones.
func TestTheOwnRepositoryIsJudgedBySettingsAloneWhateverItsGrant(t *testing.T) {
	words := [][]domain.ForgeAction{
		readWord,
		{domain.ForgePush},
		prWords,
		{domain.ForgeComment},
		{domain.ForgeReview},
		{domain.ForgeLabel},
		{domain.ForgeRead, domain.ForgePush, domain.ForgePullRequest, domain.ForgeComment, domain.ForgeReview, domain.ForgeLabel},
	}
	settings := map[string]domain.Rule{
		"initial":  initialGitHubAPI(t),
		"narrowed": apiRule(t, "github-api", "api.github.com", "github", "GET /repos/{repo}/issues/**"),
	}
	for name, gh := range settings {
		for _, w := range words {
			sameAsUngranted(t, name, gh, w)
		}
	}
}

// sameAsUngranted fails for each request on the own repository whose verdict under gh with w granted, on the own
// repository and on shop-lib, differs from its verdict with no grant.
func sameAsUngranted(t *testing.T, name string, gh domain.Rule, w []domain.ForgeAction) {
	t.Helper()
	without := grantPolicy(t)
	without.Rules[0] = gh
	with := grantPolicy(t, domain.APIGrant{Repo: shopWeb, Actions: w}, domain.APIGrant{Repo: shopLib, Actions: w})
	with.Rules[0] = gh
	for _, method := range []domain.Method{"GET", "POST", "PATCH", "PUT", "DELETE"} {
		for _, path := range ownPaths {
			if got, want := verdictOf(decide(with, "api.github.com", 443, method, path)), verdictOf(decide(without, "api.github.com", 443, method, path)); got != want {
				t.Errorf("%s Settings, grant %v: %s %s got %s, want %s as with no grant", name, w, method, path, got, want)
			}
		}
	}
}

func TestAGrantOpensNothingOnAnotherHost(t *testing.T) {
	lookalike := grantPolicy(t, domain.APIGrant{Repo: domain.Repo{Host: "github.com.evil.example", Path: shopLib.Path}, Actions: readWord})
	if v := decide(lookalike, "api.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass != nil {
		t.Errorf("a grant on a look-alike forge host: %s, want refused", verdictOf(v))
	}
	uploads := grantPolicy(t, libRead)
	uploads.Rules = append(uploads.Rules, apiRule(t, "uploads", "uploads.github.com", "github", "GET /repos/{repo}/**"))
	if v := decide(uploads, "uploads.github.com", 443, "GET", "/repos/example-org/shop-lib/contents/x"); v.pass != nil {
		t.Errorf("a granted path on uploads.github.com: %s, want refused: a grant opens GitHub's API host alone", verdictOf(v))
	}
}

// TestAGrantedReadOpensNoPathOutsideTheGrantedRepository keeps the security review's refusals: a read grant on
// shop-lib opens no other repository, no folded or escaped path, no write, and none of GitHub's paths across
// repositories.
func TestAGrantedReadOpensNoPathOutsideTheGrantedRepository(t *testing.T) {
	pol := grantPolicy(t, libRead)
	for _, c := range []struct {
		method domain.Method
		path   string
	}{
		{"GET", "/repos/example-org/ui-kit/contents/x"},
		{"GET", "/repos/example-org/shop-lib-old/contents/x"},
		{"GET", "/repos/example-org/shop-li/contents/x"},
		{"GET", "/repos/example-org/shop-lib/%2e%2e/ui-kit/contents/x"},
		{"GET", "/repos/example-org%2fshop-lib/contents/x"},
		{"GET", "/repos/example-org/shop-lib/..%2fui-kit/x"},
		{"GET", "/repos//example-org/shop-lib/contents/x"},
		{"GET", "/repos/example-org/shop-lib//contents/x"},
		{"POST", "/repos/example-org/shop-lib/pulls"},
		{"POST", "/repos/example-org/shop-lib/issues/3/comments"},
		{"GET", "/search/code"},
		{"GET", "/user/repos"},
		{"GET", "/orgs/example-org/repos"},
		{"GET", "/repositories/123/contents/x"},
		{"POST", "/graphql"},
	} {
		if v := decide(pol, "api.github.com", 443, c.method, c.path); v.pass != nil {
			t.Errorf("%s %s: %s, want refused", c.method, c.path, verdictOf(v))
		}
	}
}
