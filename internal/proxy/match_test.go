package proxy

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func entry(t *testing.T, s string) domain.Entry {
	t.Helper()
	e, err := domain.ParseEntry(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDecideRefusesMergesAndFoldedPathsWhateverTheRules(t *testing.T) {
	gh := domain.Rule{Name: "gh", Hosts: []domain.HostPort{{Host: "api.github.com", Port: 443}}, Allow: domain.Access{Entries: []domain.Entry{
		entry(t, "GET /repos/{repo}/**"), entry(t, "GET|POST|PUT /repos/{repo}/pulls/**"),
	}}, Ask: []domain.Entry{entry(t, "DELETE /repos/{repo}/**")}}
	anything := domain.Rule{Name: "any", Hosts: []domain.HostPort{{Host: "*.example.com", Port: 443}}, Allow: domain.Access{Any: true}}
	pol := &domain.Policy{Repo: domain.Repo{Host: "github.com", Path: "example-org/shop-web"}, Rules: []domain.Rule{gh, anything}}
	cases := []struct {
		host   string
		method domain.Method
		path   string
		reason domain.DenyReason
		entry  string
	}{
		{"api.github.com", "GET", "/repos/example-org/shop-web", "", ""},
		{"api.github.com", "GET", "/repos/Example-Org/Shop-Web/issues/3", "", ""},
		{"api.github.com", "POST", "/repos/example-org/shop-web/pulls", "", ""},
		{"api.github.com", "GET", "/repos/example-org/other/issues", domain.DenyRequest, "GET /repos/example-org/other/issues"},
		{"api.github.com", "PUT", "/repos/example-org/shop-web/pulls/9/merge", domain.DenyMerge, ""},
		{"api.github.com", "PUT", "/repos/example-org/shop-web/pulls/9/merge/", domain.DenyMerge, ""},
		{"a.example.com", "PUT", "/api/v3/repos/o/r/pulls/9/merge", domain.DenyMerge, ""},
		{"a.example.com", "POST", "/repos/o/r/merges", domain.DenyMerge, ""},
		{"api.github.com", "DELETE", "/repos/example-org/shop-web/labels/bug", domain.DenyAsk, "DELETE /repos/{repo}/**"},
		{"api.github.com", "GET", "/repos/example-org/shop-web/../other/x", domain.DenyRequest, ""},
		{"api.github.com", "GET", "/repos/example-org/shop-web/pulls/9%2fmerge", domain.DenyRequest, ""},
		{"api.github.com", "GET", "/repos/example-org/shop-web//x", domain.DenyRequest, ""},
		{"b.example.com", "DELETE", "/anything", "", ""},
		{"other.test", "GET", "/x", domain.DenyHost, "GET /x"},
	}
	for _, c := range cases {
		v := decide(pol, c.host, 443, c.method, c.path)
		if c.reason == "" {
			if v.pass == nil {
				t.Errorf("%s %s%s refused: %s", c.method, c.host, c.path, v.reason)
			}
			continue
		}
		if v.pass != nil || v.reason != c.reason || v.entry != c.entry {
			t.Errorf("%s %s%s: got %+v, want %s with entry %q", c.method, c.host, c.path, v, c.reason, c.entry)
		}
	}
}

func TestOnlyAnUntouchedRuleTunnels(t *testing.T) {
	anyRule := domain.Rule{Allow: domain.Access{Any: true}}
	withCred := domain.Rule{Allow: domain.Access{Any: true}, Credential: "c"}
	paths := domain.Rule{Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET /**")}}}
	if intercepts([]domain.Rule{anyRule}, "db.example.com") {
		t.Error("an any rule without a credential is intercepted")
	}
	for name, rules := range map[string][]domain.Rule{"credential": {withCred}, "paths": {paths}, "mixed": {anyRule, paths}} {
		if !intercepts(rules, "db.example.com") {
			t.Errorf("a %s rule tunnels", name)
		}
	}
	if !intercepts([]domain.Rule{anyRule}, githubAPI) {
		t.Error("GitHub's API tunnels, so a merge would pass unseen")
	}
}

func TestARepoSpecHostAloneTunnelsAndAHostWithPathsIntercepts(t *testing.T) {
	npm := domain.HostPort{Host: "registry.npmjs.org", Port: 443}
	gcs := domain.HostPort{Host: "storage.googleapis.com", Port: 443}
	spec := domain.RepoSpec{Hosts: []domain.HostAllow{
		{Host: npm},
		{Host: gcs, Allow: []domain.Entry{entry(t, "GET /chrome-for-testing-public/**")}},
	}}
	base := domain.Policy{Repo: domain.Repo{Host: "github.com", Path: "oursky/one"}, Set: map[string]bool{}}
	merged := base.WithRepoSpec(spec, 1, nil)
	if v := decide(&merged, string(npm.Host), 443, "POST", "/anything"); v.pass == nil {
		t.Errorf("a host alone refused a POST: %+v", v)
	}
	if intercepts(covering(&merged, string(npm.Host), 443), string(npm.Host)) {
		t.Error("a host alone is intercepted, so it needs /ca")
	}
	if v := decide(&merged, string(gcs.Host), 443, "GET", "/chrome-for-testing-public/x"); v.pass == nil {
		t.Errorf("a listed path was refused: %+v", v)
	}
	if v := decide(&merged, string(gcs.Host), 443, "GET", "/other-bucket/x"); v.pass != nil {
		t.Errorf("another path passed on a host with paths: %+v", v)
	}
	if !intercepts(covering(&merged, string(gcs.Host), 443), string(gcs.Host)) {
		t.Error("a host with paths is tunnelled, so its paths go unchecked")
	}
	if v := decide(&base, string(npm.Host), 443, "GET", "/x"); v.pass != nil {
		t.Errorf("a repository with no spec reached the host: %+v", v)
	}
}

func TestARepoSpecHostAloneOnAnOrgPathHostStaysIntercepted(t *testing.T) {
	gcs := domain.HostPort{Host: "storage.googleapis.com", Port: 443}
	org := domain.Policy{Repo: domain.Repo{Host: "github.com", Path: "oursky/one"}, Set: map[string]bool{}, Rules: []domain.Rule{
		{Name: "google-storage-buckets", Hosts: []domain.HostPort{gcs}, Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET|HEAD /org-bucket/**")}}},
	}}
	merged := org.WithRepoSpec(domain.RepoSpec{Hosts: []domain.HostAllow{{Host: gcs}}}, 1, nil)
	if !intercepts(covering(&merged, string(gcs.Host), 443), string(gcs.Host)) {
		t.Error("a host alone tunnelled a host an org path rule covers, bypassing its paths")
	}
}

func TestARepoSpecAddsRequestsOnlyToHostsNoOrgCredentialReaches(t *testing.T) {
	gcs := domain.HostPort{Host: "storage.googleapis.com", Port: 443}
	npm := domain.HostPort{Host: "registry.npmjs.org", Port: 443}
	cdn := domain.HostPort{Host: "cdn.example.com", Port: 443}
	org := domain.Policy{Repo: domain.Repo{Host: "github.com", Path: "oursky/other"}, Set: map[string]bool{"npm": true}, Rules: []domain.Rule{
		{Name: "google-storage-buckets", Hosts: []domain.HostPort{gcs}, Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET|HEAD /org-bucket/**")}}},
		{Name: "npm", Hosts: []domain.HostPort{npm}, Credential: "npm", Allow: domain.Access{Entries: []domain.Entry{entry(t, "GET /@oursky/**")}}},
		{Name: "cdn", Hosts: []domain.HostPort{cdn}, Allow: domain.Access{Any: true}},
	}}
	spec := domain.RepoSpec{Hosts: []domain.HostAllow{
		{Host: gcs, Allow: []domain.Entry{entry(t, "GET|HEAD /flutter_infra_release/**")}},
		{Host: npm, Allow: []domain.Entry{entry(t, "GET /left-pad")}},
		{Host: cdn, Allow: []domain.Entry{entry(t, "GET /fonts/**")}},
	}}
	merged := org.WithRepoSpec(spec, 1, nil)
	merged.Repo.Path = "oursky/nex-homecourt-app"
	cases := []struct {
		pol    *domain.Policy
		host   string
		path   string
		passes bool
	}{
		{&merged, string(gcs.Host), "/flutter_infra_release/releases/stable.json", true},
		{&merged, string(gcs.Host), "/org-bucket/x", true},
		{&org, string(gcs.Host), "/flutter_infra_release/releases/stable.json", false},
		{&org, string(gcs.Host), "/org-bucket/x", true},
		{&merged, string(npm.Host), "/left-pad", false},
		{&merged, string(npm.Host), "/@oursky/ui", true},
	}
	for _, c := range cases {
		if v := decide(c.pol, c.host, 443, "GET", c.path); (v.pass != nil) != c.passes {
			t.Errorf("repo %s GET %s%s: got %+v, want passes %v", c.pol.Repo.Path, c.host, c.path, v, c.passes)
		}
	}
	if v := decide(&merged, string(npm.Host), 443, "GET", "/@oursky/ui"); v.pass == nil || v.pass.Credential != "npm" {
		t.Errorf("the npm org rule no longer passes its own request: %+v", v)
	}
	if intercepts(covering(&merged, string(cdn.Host), 443), string(cdn.Host)) {
		t.Error("a spec entry on a host an org rule allows in full turned its tunnel into an intercept")
	}
}
