package proxy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// listed is the default graphql_mutations list of the example settings.
var listed = []string{
	"createPullRequest", "updatePullRequest", "markPullRequestReadyForReview", "convertPullRequestToDraft", "addComment",
	"updateIssueComment", "addPullRequestReview", "submitPullRequestReview", "requestReviews", "addLabelsToLabelable",
	"removeLabelsFromLabelable", "createIssue", "updateIssue",
}

// judgePolicy is a task on example-org/shop-web that may read example-org/ui-kit.
var judgePolicy = &domain.Policy{
	Repo:    domain.Repo{Host: "github.com", Path: "example-org/shop-web"},
	Allowed: []domain.Repo{{Host: "github.com", Path: "example-org/ui-kit"}, {Host: "gitlab.com", Path: "example-org/ui-docs"}},
}

// ghBody is a request body as gh sends it: the query and its variables, nothing else.
func ghBody(t *testing.T, query string) string {
	t.Helper()
	return varsBody(t, query, map[string]any{"input": map[string]any{"pullRequestId": "PR_1"}})
}

func varsBody(t *testing.T, query string, vars map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func namedBody(t *testing.T, query, op string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"query": query, "operationName": op})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ours and other are gh's variables for the task's repository and for one it may not read.
var (
	ours  = map[string]any{"owner": "example-org", "repo": "shop-web", "pr_number": 1}
	other = map[string]any{"owner": "other-org", "repo": "secret", "pr_number": 1}
)

func TestTheGraphQLJudge(t *testing.T) {
	for _, c := range judgeCases(t) {
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
}

// judgeCases are real gh request shapes and the ways a request might hide a merge.
func judgeCases(t *testing.T) []judgeCase {
	return []judgeCase{
		{name: "gh pr view, a query", body: varsBody(t, prView, ours)},
		{name: "gh pr create", body: ghBody(t, `mutation PullRequestCreate($input:CreatePullRequestInput!){createPullRequest(input: $input){pullRequest{id,url}}}`)},
		{name: "gh pr edit, title and labels", body: ghBody(t, `mutation PullRequestUpdate($input:UpdatePullRequestInput!){
			updatePullRequest(input: $input){__typename} addLabelsToLabelable(input: {labelableId: "PR_1", labelIds: ["L_1"]}){__typename}}`)},
		{
			name: "gh pr merge", body: ghBody(t, `mutation PullRequestMerge($input:MergePullRequestInput!){mergePullRequest(input: $input){clientMutationId}}`),
			reason: domain.DenyMerge, detail: "mergePullRequest",
		},
		{
			name: "gh pr merge --auto", body: ghBody(t, `mutation PullRequestAutoMerge($input:EnablePullRequestAutoMergeInput!){enablePullRequestAutoMerge(input: $input){clientMutationId}}`),
			reason: domain.DenyMerge, detail: "enablePullRequestAutoMerge",
		},
		{
			name: "a merge queue entry", body: ghBody(t, `mutation { enqueuePullRequest(input: {pullRequestId: "PR_1"}) { clientMutationId } }`),
			reason: domain.DenyMerge, detail: "enqueuePullRequest",
		},
		{
			name: "a merge mutation someone listed", body: ghBody(t, `mutation { mergeBranch(input: {}) { clientMutationId } }`),
			list: append([]string{"mergeBranch", "mergePullRequest"}, listed...), reason: domain.DenyMerge, detail: "mergeBranch",
		},
		{
			name: "a merge behind a harmless alias", body: ghBody(t, `mutation { addComment: mergePullRequest(input: {pullRequestId: "PR_1"}) { clientMutationId } }`),
			reason: domain.DenyMerge, detail: "mergePullRequest",
		},
		{name: "a listed mutation behind a merge-named alias", body: ghBody(t, `mutation { mergePullRequest: addComment(input: {subjectId: "PR_1", body: "secret-words"}) { clientMutationId } }`)},
		{
			name: "a merge in a fragment", body: ghBody(t, `mutation PullRequestCreate { ...F } fragment F on Mutation { mergePullRequest(input: {pullRequestId: "PR_1"}) { clientMutationId } }`),
			reason: domain.DenyMerge, detail: "mergePullRequest",
		},
		{
			name: "a merge in a nested inline fragment", body: ghBody(t, `mutation { ... on Mutation { ...G } } fragment G on Mutation { ... { mergePullRequest(input: {}) { clientMutationId } } }`),
			reason: domain.DenyMerge, detail: "mergePullRequest",
		},
		{name: "one fragment spread twice", body: ghBody(t, `mutation { ...F ...F } fragment F on Mutation { addComment(input: {subjectId: "PR_1", body: "x"}) { clientMutationId } }`)},
		{
			name: "a mutation off the list", body: ghBody(t, `mutation { closeIssue(input: {issueId: "I_1"}) { clientMutationId } }`),
			reason: domain.DenyGraphQL, detail: "closeIssue",
		},
		{
			name: "no mutation passes without a list", body: ghBody(t, `mutation { addComment(input: {subjectId: "PR_1", body: "x"}) { clientMutationId } }`),
			list: []string{}, reason: domain.DenyGraphQL, detail: "addComment",
		},
		{name: "a batch", body: "[" + ghBody(t, "query { viewer { login } }") + "]", reason: domain.DenyGraphQL, detail: "batch"},
		{name: "a persisted query", body: `{"extensions":{"persistedQuery":{"version":1,"sha256Hash":"abc"}},"variables":{}}`, reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "a query with an unknown key beside it", body: `{"query":"query { viewer { login } }","extensions":{}}`, reason: domain.DenyGraphQL, detail: "envelope"},
		{
			name: "two operations", body: ghBody(t, `query A { viewer { login } } mutation B { mergePullRequest(input: {}) { clientMutationId } }`),
			reason: domain.DenyGraphQL, detail: "one operation",
		},
		{name: "a subscription", body: ghBody(t, `subscription { issueUpdated { id } }`), reason: domain.DenyGraphQL, detail: "subscription"},
		{name: "a fragment cycle", body: ghBody(t, `mutation { ...F } fragment F on Mutation { ...F }`), reason: domain.DenyGraphQL, detail: "fragment"},
		{name: "a document that does not parse", body: ghBody(t, `mutation { mergePullRequest(`), reason: domain.DenyGraphQL, detail: "parse"},
		{name: "a body that is not JSON", body: "mutation { mergePullRequest }", reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "two JSON values", body: ghBody(t, "query { viewer { login } }") + `{"query":"mutation { mergePullRequest }"}`, reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "an oversized body", body: ghBody(t, "query { viewer { login } } # "+strings.Repeat("x", 64<<10)), reason: domain.DenyGraphQL, detail: "64 KiB"},
	}
}

const prView = `query PullRequestByNumber($owner: String!, $repo: String!, $pr_number: Int!) {
	repository(owner: $owner, name: $repo) { pullRequest(number: $pr_number) { id, title, state, mergeable } } }`

func TestTheGraphQLJudgeKeepsQueriesToTheTasksRepositories(t *testing.T) {
	off := domain.NotReadable("other-org/secret")
	notRead := "cannot read"
	for _, c := range []judgeCase{
		{name: "the task's repository by variables", body: varsBody(t, prView, ours)},
		{name: "the task's repository by literals, in another case", body: ghBody(t, `{ repository(owner: "Example-Org", name: "SHOP-WEB") { id } }`)},
		{name: "an allowed repository", body: ghBody(t, `{ repository(owner: "example-org", name: "ui-kit") { id } }`)},
		{name: "viewer, rateLimit and the schema", body: ghBody(t, `{ viewer { login repositories(first: 5) { nodes { name } } } rateLimit { remaining } __schema { queryType { name } } t: __type(name: "Repository") { name } __typename }`)},
		{name: "a variable's default", body: varsBody(t, `query($o: String = "example-org", $n: String = "shop-web") { repository(owner: $o, name: $n) { id } }`, nil)},
		{name: "another repository by variables", body: varsBody(t, prView, other), reason: domain.DenyGraphQL, detail: off},
		{name: "another repository by literals", body: ghBody(t, `{ repository(owner: "other-org", name: "secret") { id } }`), reason: domain.DenyGraphQL, detail: off},
		{name: "an allowed name on another forge", body: ghBody(t, `{ repository(owner: "example-org", name: "ui-docs") { id } }`), reason: domain.DenyGraphQL, detail: "example-org/ui-docs"},
		{name: "another repository beside the task's", body: ghBody(t, `{ a: repository(owner: "example-org", name: "shop-web") { id } b: repository(owner: "other-org", name: "secret") { id } }`), reason: domain.DenyGraphQL, detail: off},
		{name: "another repository behind an alias", body: ghBody(t, `{ viewer: repository(owner: "other-org", name: "secret") { id } }`), reason: domain.DenyGraphQL, detail: off},
		{name: "a field behind a repository alias", body: ghBody(t, `{ repository: search(query: "org:other-org", type: REPOSITORY, first: 5) { repositoryCount } }`), reason: domain.DenyGraphQL, detail: domain.SearchOffRepos},
		{name: "another repository in a named fragment", body: ghBody(t, `query { ...F } fragment F on Query { repository(owner: "other-org", name: "secret") { id } }`), reason: domain.DenyGraphQL, detail: off},
		{name: "another repository in an inline fragment", body: ghBody(t, `{ ... on Query { ... { repository(owner: "other-org", name: "secret") { id } } } }`), reason: domain.DenyGraphQL, detail: off},
		{name: "a variable's default overridden", body: varsBody(t, `query($o: String = "example-org") { repository(owner: $o, name: "secret") { id } }`, map[string]any{"o": "other-org"}), reason: domain.DenyGraphQL, detail: off},
		{name: "another repository by its default", body: varsBody(t, `query($o: String = "other-org") { repository(owner: $o, name: "secret") { id } }`, nil), reason: domain.DenyGraphQL, detail: off},
		{name: "a variable set to null", body: varsBody(t, `query($o: String = "example-org") { repository(owner: $o, name: "shop-web") { id } }`, map[string]any{"o": nil}), reason: domain.DenyGraphQL, detail: notRead},
		{name: "a variable that is not a string", body: varsBody(t, prView, map[string]any{"owner": []string{"example-org"}, "repo": "shop-web"}), reason: domain.DenyGraphQL, detail: notRead},
		{name: "a variable with no value or default", body: varsBody(t, prView, map[string]any{"repo": "shop-web"}), reason: domain.DenyGraphQL, detail: notRead},
		{name: "no owner", body: ghBody(t, `{ repository(name: "shop-web") { id } }`), reason: domain.DenyGraphQL, detail: notRead},
		{name: "an owner given twice", body: ghBody(t, `{ repository(owner: "example-org", owner: "other-org", name: "shop-web") { id } }`), reason: domain.DenyGraphQL, detail: notRead},
		{name: "an owner that is an enum", body: ghBody(t, `{ repository(owner: example, name: "shop-web") { id } }`), reason: domain.DenyGraphQL, detail: notRead},
		{name: "variables that are not an object", body: `{"query":"{ viewer { login } }","variables":["x"]}`, reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "two operations with an operationName", body: namedBody(t, `query A { viewer { login } } query B { repository(owner: "other-org", name: "secret") { id } }`, "A"), reason: domain.DenyGraphQL, detail: "one operation"},
		{name: "a query that does not parse", body: ghBody(t, `{ repository(owner: "example-org", `), reason: domain.DenyGraphQL, detail: "parse"},
		{name: "a node, which the proxy looks up", body: ghBody(t, `{ node(id: "PR_1") { id } }`)},
		{name: "a node by an id the judge cannot read", body: varsBody(t, `query($id: ID!) { node(id: $id) { id } }`, nil), reason: domain.DenyGraphQL, detail: notRead},
		{name: "a persisted query with no text", body: `{"query":"","variables":{},"operationName":"PullRequestList"}`, reason: domain.DenyGraphQL, detail: "envelope"},
	} {
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
	for _, root := range []string{
		`nodes(ids: ["R_1"]) { id }`,
		`resource(url: "https://github.com/other-org/secret") { url }`, `organization(login: "other-org") { id }`,
		`user(login: "someone") { id }`, `repositoryOwner(login: "other-org") { id }`, `license(key: "mit") { id }`,
	} {
		name := root[:strings.IndexAny(root, "(")]
		c := judgeCase{name: "root " + name, body: ghBody(t, "{ "+root+" }"), reason: domain.DenyGraphQL, detail: "query " + name + " is not allowed"}
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
}

// prSearch is the search gh pr list sends for --author, --label and --search, and prStatus gh pr status's two.
const (
	prSearch = `query PullRequestSearch($q: String!, $limit: Int!) { search(query: $q, type: ISSUE, first: $limit) { issueCount nodes { ... on PullRequest { number } } } }`
	prStatus = `query PullRequestStatus($owner: String!, $repo: String!, $viewerQuery: String!, $reviewerQuery: String!) {
		repository(owner: $owner, name: $repo) { id }
		viewerCreated: search(query: $viewerQuery, type: ISSUE, first: 10) { issueCount }
		reviewRequested: search(query: $reviewerQuery, type: ISSUE, first: 10) { issueCount } }`
)

func TestTheGraphQLJudgeKeepsASearchToTheTasksRepositories(t *testing.T) {
	q := func(s string) string { return varsBody(t, prSearch, map[string]any{"q": s, "limit": 30}) }
	status := func(viewer, reviewer string) string {
		return varsBody(t, prStatus, map[string]any{"owner": "example-org", "repo": "shop-web", "viewerQuery": viewer, "reviewerQuery": reviewer})
	}
	off := domain.SearchOffRepos
	for _, c := range []judgeCase{
		{name: "gh pr list --author", body: q("author:app/dependabot repo:example-org/shop-web state:open type:pr")},
		{name: "gh pr list --label", body: q("label:x repo:example-org/shop-web state:open type:pr")},
		{name: "gh pr list --search with a phrase", body: q(`repo:example-org/shop-web is:pr "fix the checkout" label:"needs review"`)},
		{name: "the repository in another case", body: q("REPO:Example-Org/Shop-Web is:pr")},
		{name: "the task's and an allowed repository", body: q("repo:example-org/shop-web repo:example-org/ui-kit is:pr")},
		{name: "an excluded label or author", body: q("repo:example-org/shop-web -label:wip -author:someone")},
		{name: "gh pr status, two aliased searches", body: status("repo:example-org/shop-web state:open is:pr author:me", "repo:example-org/shop-web state:open review-requested:me")},
		{name: "a literal query", body: ghBody(t, `{ search(query: "repo:example-org/shop-web is:issue", type: ISSUE, first: 5) { issueCount } }`)},
		{name: "a variable's default", body: varsBody(t, `query($q: String = "repo:example-org/shop-web") { search(query: $q, type: ISSUE, first: 1) { issueCount } }`, nil)},
		{name: "no repo:", body: q("is:pr author:app/dependabot"), reason: domain.DenyGraphQL, detail: off},
		{name: "another repository", body: q("repo:other-org/secret is:pr"), reason: domain.DenyGraphQL, detail: off},
		{name: "two repositories, one foreign", body: q("repo:example-org/shop-web repo:other-org/secret"), reason: domain.DenyGraphQL, detail: off},
		{name: "an allowed name on another forge", body: q("repo:example-org/ui-docs"), reason: domain.DenyGraphQL, detail: off},
		{name: "an org", body: q("repo:example-org/shop-web org:other-org"), reason: domain.DenyGraphQL, detail: off},
		{name: "a user", body: q("repo:example-org/shop-web user:someone"), reason: domain.DenyGraphQL, detail: off},
		{name: "an owner", body: q("repo:example-org/shop-web Owner:other-org"), reason: domain.DenyGraphQL, detail: off},
		{name: "an excluded repository", body: q("repo:example-org/shop-web -repo:example-org/ui-kit"), reason: domain.DenyGraphQL, detail: off},
		{name: "an OR beside the repository", body: q("repo:example-org/shop-web OR is:public"), reason: domain.DenyGraphQL, detail: off},
		{name: "gh pr list --search, the text in a group", body: q("( foo OR bar ) repo:example-org/shop-web state:open type:pr")},
		{name: "a quoted parenthesis", body: q(`repo:example-org/shop-web "a (b"`)},
		{name: "the only repo: inside a group", body: q("(repo:example-org/shop-web) is:pr"), reason: domain.DenyGraphQL, detail: off},
		{name: "a foreign repo: inside a group", body: q("repo:example-org/shop-web (foo OR repo:other-org/secret)"), reason: domain.DenyGraphQL, detail: off},
		{name: "NOT before the repository", body: q("NOT repo:example-org/shop-web is:pr"), reason: domain.DenyGraphQL, detail: off},
		{name: "an unclosed group", body: q("repo:example-org/shop-web ( foo"), reason: domain.DenyGraphQL, detail: off},
		{name: "a group closed too soon", body: q(") repo:example-org/shop-web ("), reason: domain.DenyGraphQL, detail: off},
		{name: "repo: only inside quotes", body: q(`"repo:example-org/shop-web" is:pr`), reason: domain.DenyGraphQL, detail: off},
		{name: "an unclosed quote hiding a repository", body: q(`repo:example-org/shop-web "x repo:other-org/secret`), reason: domain.DenyGraphQL, detail: off},
		{name: "gh pr status on another repository", body: status("repo:example-org/shop-web is:pr", "repo:other-org/secret is:pr"), reason: domain.DenyGraphQL, detail: off},
		{name: "a variable-supplied foreign query", body: varsBody(t, `query($q: String = "repo:example-org/shop-web") { search(query: $q, type: ISSUE, first: 1) { issueCount } }`, map[string]any{"q": "repo:other-org/secret"}), reason: domain.DenyGraphQL, detail: off},
		{name: "an unresolvable variable", body: varsBody(t, prSearch, map[string]any{"limit": 30}), reason: domain.DenyGraphQL, detail: off},
		{name: "a query that is not a string", body: varsBody(t, prSearch, map[string]any{"q": 7}), reason: domain.DenyGraphQL, detail: off},
		{name: "no query", body: ghBody(t, `{ search(type: ISSUE, first: 1) { issueCount } }`), reason: domain.DenyGraphQL, detail: off},
	} {
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
}

// refWrites write a git ref or a commit to a branch, and protection changes what guards a branch. Each is in
// GitHub's GraphQL schema (docs.github.com/public/fpt/schema.docs.graphql).
var (
	refWrites = []string{
		"createCommitOnBranch", "createRef", "updateRef", "updateRefs", "deleteRef", "createLinkedBranch",
		"updatePullRequestBranch", "revertPullRequest",
	}
	protection = []string{
		"createBranchProtectionRule", "updateBranchProtectionRule", "deleteBranchProtectionRule",
		"createRepositoryRuleset", "updateRepositoryRuleset", "deleteRepositoryRuleset",
		"updateEnterpriseMembersCanUpdateProtectedBranchesSetting",
	}
)

const pushThroughGit = "writing a git ref through GraphQL is not allowed from a task: push through git, where the task's push grant applies"

func TestTheGraphQLJudgeRefusesRefWritesWhateverTheListSays(t *testing.T) {
	all := append(append(append([]string{}, listed...), refWrites...), protection...)
	var cases []judgeCase
	for _, m := range refWrites {
		cases = append(cases, judgeCase{
			name: m, body: ghBody(t, "mutation { "+m+"(input: {}) { clientMutationId } }"),
			list: all, reason: domain.DenyPush, detail: pushThroughGit + " (mutation " + m + ")",
		})
	}
	for _, m := range protection {
		cases = append(cases, judgeCase{
			name: m, body: ghBody(t, "mutation { "+m+"(input: {}) { clientMutationId } }"),
			list: all, reason: domain.DenyProtected, detail: "changing branch protection is not allowed from a task (mutation " + m + ")",
		})
	}
	cases = append(cases, judgeCase{
		name: "a permitted mutation beside them on the list", list: all,
		body: ghBody(t, `mutation { addComment(input: {subjectId: "PR_1", body: "x"}) { clientMutationId } }`),
	})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
}

func TestTheGraphQLJudgeSeesARefWriteHowEverItHides(t *testing.T) {
	all := append(append([]string{}, listed...), refWrites...)
	refused := pushThroughGit + " (mutation createRef)"
	createRef := `createRef(input: {repositoryId: "R_1", name: "refs/heads/main", oid: "abc"}) { clientMutationId }`
	comment := `addComment(input: {subjectId: "PR_1", body: "x"}) { clientMutationId }`
	twoQueries := func(second string) string {
		first, _ := json.Marshal("mutation { " + createRef + " }")
		other, _ := json.Marshal("mutation { " + comment + " }")
		return `{"query":` + string(first) + `,"` + second + `":` + string(other) + "}"
	}
	for _, c := range []judgeCase{
		{name: "behind a permitted alias", body: ghBody(t, "mutation { addComment: "+createRef+" }")},
		{name: "beside a permitted mutation", body: ghBody(t, "mutation { "+comment+" "+createRef+" }")},
		{name: "in a named fragment", body: ghBody(t, "mutation M { ...F } fragment F on Mutation { "+createRef+" }")},
		{name: "in nested inline fragments", body: ghBody(t, "mutation { ... on Mutation { ... { "+createRef+" } } }")},
		{name: "skipped by a directive", body: ghBody(t, "mutation { createRef(input: {}) @skip(if: true) { clientMutationId } }")},
		{name: "with its input in variables", body: varsBody(t, "mutation M($input: CreateRefInput!) { createRef(input: $input) { clientMutationId } }",
			map[string]any{"input": map[string]any{"repositoryId": "R_1", "name": "refs/heads/main", "oid": "abc"}})},
		{name: "its name escaped in the JSON", body: `{"query":"mutation { \u0063reateRef(input: {}) { clientMutationId } }"}`},
		{name: "a second copy of query in the envelope", body: twoQueries("query"), reason: domain.DenyGraphQL, detail: "envelope"},
		{
			name:   "a merge in the first of two query keys",
			body:   `{"query":"mutation { mergePullRequest(input: {}) { clientMutationId } }","query":"mutation { __typename }"}`,
			reason: domain.DenyGraphQL, detail: "envelope",
		},
		{name: "a second query key in another case", body: twoQueries("QUERY"), reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "a key in another case", body: strings.Replace(ghBody(t, "mutation { "+comment+" }"), `"query"`, `"Query"`, 1), reason: domain.DenyGraphQL, detail: "envelope"},
		{name: "a second operation picked by operationName", body: namedBody(t, "mutation A { "+comment+" } mutation B { "+createRef+" }", "A"), reason: domain.DenyGraphQL, detail: "one operation"},
	} {
		c.list = all
		if c.reason == "" {
			c.reason, c.detail = domain.DenyPush, refused
		}
		t.Run(c.name, func(t *testing.T) { c.check(t) })
	}
}

type judgeCase struct {
	name   string
	body   string
	list   []string
	reason domain.DenyReason
	detail string
}

func (c judgeCase) check(t *testing.T) {
	t.Helper()
	list := c.list
	if list == nil {
		list = listed
	}
	reason, detail, ok := judgeGraphQL([]byte(c.body), list, judgePolicy, true)
	switch {
	case c.reason == "" && !ok:
		t.Fatalf("refused (%s: %s), want it passed", reason, detail)
	case c.reason == "":
	case ok || reason != c.reason || !strings.Contains(detail, c.detail):
		t.Fatalf("got ok=%v %s %q, want %s naming %q", ok, reason, detail, c.reason, c.detail)
	case strings.Contains(detail, "PR_1") || strings.Contains(detail, "secret-words"):
		t.Fatalf("the reason %q carries a value", detail)
	}
}
