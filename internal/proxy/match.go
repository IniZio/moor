package proxy

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/IniZio/moor/internal/domain"
)

// githubAPI is the host whose GraphQL requests the judge reads under any rule, so that no rule can let a merge
// through unseen. On another host a rule that lists its mutations lets through only a POST of JSON to graphQLPath,
// which readGraphQL reads.
const (
	githubAPI   = "api.github.com"
	graphQLPath = "/graphql"
	onlyGraphQL = "a rule that has graphql_mutations lets through only a POST of JSON to /graphql"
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
// it is refused, with the covering rule, the entry Allow would add, the advice for a fetch of another repository, and
// the repository off the read set whose forge grant a fetch lacks, refused now or when the forge asks a credential.
type verdict struct {
	pass   *domain.Rule
	bound  string
	reason domain.DenyReason
	detail string
	rule   string
	entry  string
	advice string
	forge  domain.Repo
	// copy is the copy of the Try that measures the task that the request goes to, in place of the forge.
	copy *domain.Copy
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
// then the first rule that allows it passes it. A fetch no rule passes of a repository off the read set lacks a forge
// grant. It fails closed.
func decide(pol *domain.Policy, host string, port int, method domain.Method, path string) verdict {
	rules := covering(pol, host, port)
	if len(rules) == 0 {
		return verdict{reason: domain.DenyHost, entry: domain.Suggest(method, path, pol.Repo)}
	}
	refused := verdict{reason: domain.DenyRequest, rule: rules[0].Name, entry: domain.Suggest(method, path, pol.Repo)}
	if !clean(path) {
		return unclean(rules, host, refused)
	}
	if mergesREST(method, path) {
		return verdict{reason: domain.DenyMerge, detail: mergeMessage, rule: rules[0].Name}
	}
	for _, r := range rules {
		if i := slices.IndexFunc(r.Ask, func(e domain.Entry) bool { _, ok := matches(e, pol, method, path); return ok }); i >= 0 {
			return verdict{reason: domain.DenyAsk, rule: r.Name, entry: r.Ask[i].String()}
		}
	}
	advice, off := otherFetch(pol, rules, method, path)
	v, ok := allows(pol, rules, method, asFetch(pol, method, gitPath(path)))
	if !ok {
		v, ok = grantAllows(pol, rules, host, method, path)
	}
	if ok {
		if v.bound == "" {
			v.advice, v.forge = advice, off
		}
		return v
	}
	return refusedFetch(refused, advice, cmp.Or(off, apiRead(pol, host, method, path)))
}

// reads is true for a forge call that reads, as forgeCall names it: a git fetch, or a GET or HEAD of GitHub's API. A
// repository settings' read list opens these on another repository.
func reads(action string) bool {
	return action == gitClone || action == http.MethodGet || action == http.MethodHead
}

// apiRead is the repository a GET or HEAD of GitHub's API under /repos/{owner}/{name} reads, when it is another one
// than the task's that its repository settings' read list would open and has not, else none.
func apiRead(pol *domain.Policy, host string, method domain.Method, path string) domain.Repo {
	segs := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 4)
	if host != githubAPI || (method != "GET" && method != "HEAD") || len(segs) < 3 || segs[0] != "repos" || segs[1] == "" || segs[2] == "" {
		return domain.Repo{}
	}
	repo := domain.Repo{Host: pol.Repo.Host, Path: domain.RepoPath(segs[1] + "/" + segs[2])}
	if !pol.ReadListReaches(repo) || slices.ContainsFunc(pol.Ungranted.Granted, func(r domain.Repo) bool { return sameRepo(r, repo) }) {
		return domain.Repo{}
	}
	return repo
}

// refusedFetch is the refusal of a request no rule passes: for a fetch or API read of off, a repository off the read
// set, its missing forge grant, and for another fetch the advice in place of an entry to add.
func refusedFetch(refused verdict, advice string, off domain.Repo) verdict {
	if off.Path != "" {
		return verdict{reason: domain.DenyForge, rule: refused.rule, forge: off}
	}
	if advice != "" {
		refused.entry, refused.advice = "", advice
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

// grantAllows passes a request to GitHub's API on a repository the task's grants name, by a rule that adds the GitHub
// App's credential, the one Ungranted names, with that repository bound so the token is its own. A rule of any other
// credential carries no grant. The task's own repository gains nothing here, since what opens is within its rules.
func grantAllows(pol *domain.Policy, rules []domain.Rule, host string, method domain.Method, path string) (verdict, bool) {
	if host != githubAPI {
		return verdict{}, false
	}
	for i, r := range rules {
		if !slices.Contains(pol.Ungranted.Credentials, r.Credential) {
			continue
		}
		for _, g := range pol.APIGrants {
			if g.Repo.Host == pol.Repo.Host && granted(r, g, method, path) {
				return verdict{pass: &rules[i], bound: string(g.Repo.Path)}, true
			}
		}
	}
	return verdict{}, false
}

// granted is true when both bounds open the request on g's repository: an entry of r with {repo} as that repository,
// and the row of the table for g's actions, which a HEAD passes where a GET does. An entry with no {repo} that matches
// has passed the request already. Settings narrowed narrow every grant, and no row opens what they do not.
func granted(r domain.Rule, g domain.APIGrant, method domain.Method, path string) bool {
	repo := string(g.Repo.Path)
	row := method
	if method == http.MethodHead {
		row = http.MethodGet
	}
	opens := func(e domain.Entry) bool { return bind(e, repo, "", method, path) }
	return slices.ContainsFunc(r.Allow.Entries, opens) && slices.ContainsFunc(domain.APIEntries(g.Repo, g.Actions), func(e domain.Entry) bool { return bind(e, repo, "", row, path) })
}

// asFetch is the path a request is judged by: for a push to a repository the task's grants give push on, the fetch of
// it, so the push passes where that fetch does, with that repository's credential. Any other request is judged as it is.
func asFetch(pol *domain.Policy, method domain.Method, path string) string {
	if _, ok := pol.Pushable(pushed(method, path)); !ok {
		return path
	}
	return strings.TrimSuffix(path, receivePack) + "/git-upload-pack"
}

// gitPath is path with the .git a git smart HTTP path may leave off put back on its repository, so the rules written
// for the .git path judge both forms; GitHub serves the two alike. Any other path is returned as it came.
func gitPath(path string) string {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segs) < 3 || segs[0] == "" || segs[1] == "" || strings.HasSuffix(segs[1], ".git") {
		return path
	}
	end := "/" + strings.Join(segs[2:], "/")
	if !slices.Contains(gitServices, end) {
		return path
	}
	return "/" + segs[0] + "/" + segs[1] + ".git" + end
}

// pushed is the owner/name of POST /owner/name.git/git-receive-pack, else empty.
func pushed(method domain.Method, path string) string {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if method != "POST" || len(segs) != 3 || !strings.EqualFold(segs[2], strings.TrimPrefix(receivePack, "/")) || segs[0] == "" {
		return ""
	}
	if name := strings.TrimSuffix(segs[1], ".git"); name != "" {
		return segs[0] + "/" + name
	}
	return ""
}

// otherFetch says why a git fetch of another repository than the task's, on a git rule's host, cannot pass, and names
// that repository when it is off the read set.
func otherFetch(pol *domain.Policy, rules []domain.Rule, method domain.Method, path string) (string, domain.Repo) {
	repo := fetched(method, path)
	git := slices.IndexFunc(rules, fetchesRepos)
	if repo == "" || git < 0 || strings.EqualFold(repo, string(pol.Repo.Path)) {
		return "", domain.Repo{}
	}
	if _, ok := pol.Lists(repo); !ok {
		return domain.NotReadable(repo), domain.Repo{Host: pol.Repo.Host, Path: domain.RepoPath(repo)}
	}
	if slices.ContainsFunc(rules, domain.Rule.Reads) {
		return "", domain.Repo{}
	}
	return domain.NotRead(repo, rules[git].Name), domain.Repo{}
}

func fetchesRepos(r domain.Rule) bool {
	return slices.ContainsFunc(r.Allow.Entries, func(e domain.Entry) bool { return e.Reads() || strings.Contains(e.Path, domain.RepoMark) })
}

// fetched is the owner/name of GET /owner/name.git/info/refs or POST /owner/name.git/git-upload-pack, else empty.
func fetched(method domain.Method, path string) string {
	segs := strings.Split(strings.ToLower(strings.TrimPrefix(path, "/")), "/")
	fetch := (method == "GET" && len(segs) == 4 && segs[2] == "info" && segs[3] == "refs") ||
		(method == "POST" && len(segs) == 3 && segs[2] == "git-upload-pack")
	if !fetch || segs[0] == "" || strings.TrimSuffix(segs[1], ".git") == "" {
		return ""
	}
	return segs[0] + "/" + strings.TrimSuffix(segs[1], ".git")
}

// unclean passes a path clean refuses only under a rule open to every request, off GitHub's API, and else refuses it
// with no entry to add.
func unclean(rules []domain.Rule, host string, refused verdict) verdict {
	if i := slices.IndexFunc(rules, open); i >= 0 && host != githubAPI {
		return verdict{pass: &rules[i]}
	}
	refused.entry = ""
	return refused
}

// open is true for a rule that passes every request and adds nothing: no path it matches, so a path clean refuses,
// such as an npm scoped package's /@types%2fnode, passes it as it is.
func open(r domain.Rule) bool {
	return r.Allow.Any && len(r.Ask) == 0 && r.Credential == ""
}

// matches is true when the entry passes the request, with {repo} as the task's repository and {allowed} as any member
// of its read set on the task's forge. It gives the repository the entry bound, empty for an entry that names neither.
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
