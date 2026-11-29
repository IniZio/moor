package proxy

import (
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/IniZio/moor/internal/domain"
)

// githubAPI is the host whose GraphQL requests the judge reads and whose tunnels are always intercepted, so that
// no rule can let a merge through unseen.
const (
	githubAPI   = "api.github.com"
	graphQLPath = "/graphql"
)

type route struct {
	method  domain.Method
	pattern string
}

// mergeRoutes are the REST routes that merge, refused on every host whatever the rules say.
var mergeRoutes = []route{
	{"PUT", "**/repos/*/*/pulls/*/merge"},
	{"POST", "**/repos/*/*/merges"},
	{"POST", "**/repos/*/*/merge-upstream"},
}

// verdict is what the policy says of one request: the rule that passes it and the repository its entry bound, or why
// it is refused, with the covering rule, the entry Allow would add, and the repository off the allowed list it fetched.
type verdict struct {
	pass     *domain.Rule
	bound    string
	reason   domain.DenyReason
	detail   string
	rule     string
	entry    string
	unlisted string
}

// covering lists the rules that name host and port.
func covering(pol *domain.Policy, host string, port int) []domain.Rule {
	var out []domain.Rule
	for _, r := range pol.Rules {
		if r.Covers(host, port) {
			out = append(out, r)
		}
	}
	return out
}

// decide judges one request seen in full. A merge is refused first, an ask entry holds the request next, and
// then the first rule that allows it passes it. It fails closed.
func decide(pol *domain.Policy, host string, port int, method domain.Method, path string) verdict {
	rules := covering(pol, host, port)
	if len(rules) == 0 {
		return verdict{reason: domain.DenyHost, entry: domain.Suggest(method, path, pol.Repo)}
	}
	refused := verdict{reason: domain.DenyRequest, rule: rules[0].Name, entry: domain.Suggest(method, path, pol.Repo)}
	if !clean(path) {
		refused.entry = ""
		return refused
	}
	if mergesREST(method, path) {
		return verdict{reason: domain.DenyMerge, detail: mergeMessage, rule: rules[0].Name}
	}
	for _, r := range rules {
		if i := slices.IndexFunc(r.Ask, func(e domain.Entry) bool { _, ok := matches(e, pol, method, path); return ok }); i >= 0 {
			return verdict{reason: domain.DenyAsk, rule: r.Name, entry: r.Ask[i].String()}
		}
	}
	if v, ok := allows(pol, rules, method, path); ok {
		return v
	}
	if repo := unlisted(rules, method, path); repo != "" {
		refused.entry, refused.unlisted = "", repo
	}
	return refused
}

// allows is the first rule that passes the request, with the repository its entry bound.
func allows(pol *domain.Policy, rules []domain.Rule, method domain.Method, path string) (verdict, bool) {
	for _, r := range rules {
		if r.Allow.Any {
			return verdict{pass: &r}, true
		}
		for _, e := range r.Allow.Entries {
			if bound, ok := matches(e, pol, method, path); ok {
				return verdict{pass: &r, bound: bound}, true
			}
		}
	}
	return verdict{}, false
}

// unlisted is the repository that an {allowed} entry would fetch on this path were it on the allowed list.
func unlisted(rules []domain.Rule, method domain.Method, path string) string {
	for _, r := range rules {
		for _, e := range r.Allow.Entries {
			if repo := wouldBind(e, method, path); e.Reads() && repo != "" {
				return repo
			}
		}
	}
	return ""
}

// wouldBind is the owner/name in the path that the {allowed} entry would match as.
func wouldBind(e domain.Entry, method domain.Method, path string) string {
	segs := strings.Split(strings.ToLower(path), "/")
	for i := 1; i+1 < len(segs); i++ {
		repo := segs[i] + "/" + strings.TrimSuffix(segs[i+1], ".git")
		if segs[i] != "" && !strings.HasSuffix(repo, "/") && bind(e, "", repo, method, path) {
			return repo
		}
	}
	return ""
}

// intercepts is true when a tunnel to host must be opened to judge its requests: a rule that covers it lists
// paths, asks, or adds a credential, or the host is GitHub's API. Any other allowed host is tunnelled untouched.
func intercepts(rules []domain.Rule, host string) bool {
	return host == githubAPI || slices.ContainsFunc(rules, func(r domain.Rule) bool {
		return !r.Allow.Any || len(r.Ask) > 0 || r.Credential != ""
	})
}

// matches is true when the entry passes the request, with {repo} as the task's repository and {allowed} as any allowed
// one on the task's forge. It gives the repository the entry bound, empty for an entry that names neither.
func matches(e domain.Entry, pol *domain.Policy, method domain.Method, path string) (string, bool) {
	repo := string(pol.Repo.Path)
	if !e.Reads() {
		bound := ""
		if strings.Contains(e.Path, domain.RepoMark) {
			bound = repo
		}
		return bound, bind(e, repo, "", method, path)
	}
	for _, a := range pol.Allowed {
		if a.Host == pol.Repo.Host && bind(e, repo, string(a.Path), method, path) {
			return string(a.Path), true
		}
	}
	return "", false
}

// bind matches with {repo} as repo and {allowed} as allowed, without case, as GitHub's names compare.
func bind(e domain.Entry, repo, allowed string, method domain.Method, path string) bool {
	if !slices.Contains(e.Methods, method) || (repo == "" && strings.Contains(e.Path, domain.RepoMark)) || (allowed == "" && e.Reads()) {
		return false
	}
	pattern := strings.ToLower(strings.NewReplacer(domain.RepoMark, repo, domain.AllowedMark, allowed).Replace(e.Path))
	ok, err := doublestar.Match(pattern, strings.ToLower(path))
	return err == nil && ok
}

// branchMatches is true when the pattern names the branch, written without refs/heads/. Names compare without case.
func branchMatches(p domain.BranchPattern, branch string) bool {
	ok, err := doublestar.Match(strings.ToLower(string(p)), strings.ToLower(branch))
	return err == nil && ok
}

func mergesREST(method domain.Method, path string) bool {
	path = strings.ToLower(strings.TrimSuffix(path, "/"))
	return slices.ContainsFunc(mergeRoutes, func(m route) bool {
		ok, err := doublestar.Match(m.pattern, path)
		return m.method == method && err == nil && ok
	})
}

// clean is true for a path with no empty, . or .. segment past its first slash and no escaped slash, dot or
// backslash, any of which an upstream might fold into another path than the one judged.
func clean(path string) bool {
	lower := strings.ToLower(path)
	if !strings.HasPrefix(path, "/") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%2e") || strings.Contains(lower, "%5c") {
		return false
	}
	segs := strings.Split(path[1:], "/")
	for i, s := range segs {
		if s == "." || s == ".." || (s == "" && i != len(segs)-1) {
			return false
		}
	}
	return true
}
