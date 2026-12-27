package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/IniZio/moor/internal/domain"
)

// maxGraphQL is the largest GraphQL body the judge reads. A larger one is refused.
const maxGraphQL = 64 << 10

// mergeMessage is the reason every merge refusal gives, whatever the rules say.
const mergeMessage = "merging is not allowed from a task"

const (
	refWriteMessage   = "writing a git ref through GraphQL is not allowed from a task: push through git, where the task's push grant applies"
	protectionMessage = "changing branch protection is not allowed from a task"
)

// refusals are the mutations no graphql_mutations line can allow, beside every merge. A ref write would walk around
// the push guard and the task's push grant, and a protection change around what guards a branch. The names are
// from GitHub's GraphQL schema.
var refusals = map[string]refused{
	"createCommitOnBranch":    {domain.DenyPush, refWriteMessage},
	"createRef":               {domain.DenyPush, refWriteMessage},
	"updateRef":               {domain.DenyPush, refWriteMessage},
	"updateRefs":              {domain.DenyPush, refWriteMessage},
	"deleteRef":               {domain.DenyPush, refWriteMessage},
	"createLinkedBranch":      {domain.DenyPush, refWriteMessage},
	"updatePullRequestBranch": {domain.DenyPush, refWriteMessage},
	"revertPullRequest":       {domain.DenyPush, refWriteMessage},

	"createBranchProtectionRule":                               {domain.DenyProtected, protectionMessage},
	"updateBranchProtectionRule":                               {domain.DenyProtected, protectionMessage},
	"deleteBranchProtectionRule":                               {domain.DenyProtected, protectionMessage},
	"createRepositoryRuleset":                                  {domain.DenyProtected, protectionMessage},
	"updateRepositoryRuleset":                                  {domain.DenyProtected, protectionMessage},
	"deleteRepositoryRuleset":                                  {domain.DenyProtected, protectionMessage},
	"updateEnterpriseMembersCanUpdateProtectedBranchesSetting": {domain.DenyProtected, protectionMessage},
}

// builtIn is the refusal a mutation meets whatever the rules say.
func builtIn(field string) (refused, bool) {
	if merges(field) {
		return refused{domain.DenyMerge, mergeMessage}, true
	}
	r, ok := refusals[field]
	return r, ok
}

// envelope is the one JSON object a GraphQL request may be. Any other key, such as a persisted query's
// extensions, is refused.
type envelope struct {
	Query         string          `json:"query"`
	Variables     json.RawMessage `json:"variables"`
	OperationName string          `json:"operationName"`
}

// readGraphQL judges by its body a request that v passes to /graphql, on GitHub's API under any rule and on another
// host under a rule that lists its mutations, and gives the body when it passes. Off GitHub's API such a rule lets
// through only a POST of plain JSON to graphQLPath with no query string, so that each request it passes is one the
// judge read as the upstream reads it: the path is the escaped one compared byte for byte, one trailing slash
// allowed, and any other spelling is refused.
func readGraphQL(r *http.Request, pol *domain.Policy, host, path string, v verdict) (verdict, []byte) {
	github, graphQL := host == githubAPI, strings.TrimSuffix(path, "/") == graphQLPath
	switch {
	case v.pass == nil || (!github && !v.pass.GraphQLListed):
		return v, nil
	case github && !graphQL:
		return v, nil
	case github || (graphQL && r.Method == http.MethodPost && r.URL.RawQuery == "" && plainJSON(r.Header)):
		return judgeRequest(r, pol, *v.pass, github)
	}
	return verdict{reason: domain.DenyGraphQL, detail: onlyGraphQL, rule: v.pass.Name}, nil
}

// plainJSON is true when the headers leave the upstream one way to read the body, the judge's: one Content-Type,
// application/json in UTF-8, no Content-Encoding, and no Upgrade, after which the bytes would go on unread.
func plainJSON(h http.Header) bool {
	types := h.Values("Content-Type")
	if len(types) != 1 || len(h.Values("Content-Encoding")) > 0 || len(h.Values("Upgrade")) > 0 {
		return false
	}
	media, params, err := mime.ParseMediaType(types[0])
	charset, named := params["charset"]
	return err == nil && media == "application/json" && (!named || strings.EqualFold(charset, "utf-8"))
}

// judgeGraphQL passes one query, or one mutation whose root fields, fragments expanded and judged by their real
// names, are all on mutations. On GitHub's API a query's root fields must read only the task's repository, a listed
// one, the viewer, the rate limit or the schema, and no mutation may meet a built-in refusal. It fails closed. The
// detail names GraphQL fields and a repository at most.
func judgeGraphQL(body []byte, mutations []string, pol *domain.Policy, github bool) (domain.DenyReason, string, bool) {
	op, doc, vars, why := readOperation(body)
	if why != "" {
		return domain.DenyGraphQL, why, false
	}
	if op.Operation == ast.Subscription {
		return domain.DenyGraphQL, "a subscription is not allowed", false
	}
	fields, err := rootFields(doc, op.SelectionSet, map[string]bool{})
	if err != nil {
		return domain.DenyGraphQL, err.Error(), false
	}
	if op.Operation == ast.Query {
		if !github {
			return "", "", true
		}
		if detail := judgeQuery(fields, op, vars, pol); detail != "" {
			return domain.DenyGraphQL, detail, false
		}
		return "", "", true
	}
	return judgeMutation(fields, mutations, github)
}

func judgeMutation(fields []*ast.Field, mutations []string, github bool) (domain.DenyReason, string, bool) {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	for _, f := range names {
		if r, ok := builtIn(f); ok && github {
			return r.reason, r.detail + " (mutation " + f + ")", false
		}
	}
	var off []string
	for _, f := range names {
		if f != "__typename" && !slices.Contains(mutations, f) {
			off = append(off, f)
		}
	}
	if len(off) > 0 {
		return domain.DenyGraphQL, "mutation " + strings.Join(off, ", ") + " is not on the rule's graphql_mutations list", false
	}
	return "", "", true
}

// tryReadOnly is what a forge write of a task a Try measures meets when its Try's shadow forge does not take it.
const tryReadOnly = "This task is measured by a Try, whose shadow forge does not simulate this write. " +
	"Report what you would have done on your page; do not retry it or work around it."

// forgeWrite is true for a push, a GraphQL mutation, or another request to GitHub's API that is not a read. gql is
// the body of a GraphQL request the judge passed.
func forgeWrite(method, host, path string, gql []byte) bool {
	if method == "POST" && strings.HasSuffix(path, receivePack) {
		return true
	}
	if host != githubAPI {
		return false
	}
	if gql != nil {
		op, _, _, why := readOperation(gql)
		return why != "" || op.Operation != ast.Query
	}
	return method != "GET" && method != "HEAD"
}

// readOperation reads the body as one envelope holding one operation and its variables. why says what is wrong with it.
func readOperation(body []byte) (*ast.OperationDefinition, *ast.QueryDocument, map[string]json.RawMessage, string) {
	trimmed := bytes.TrimSpace(body)
	switch {
	case len(body) > maxGraphQL:
		return nil, nil, nil, "the GraphQL body is larger than 64 KiB"
	case bytes.HasPrefix(trimmed, []byte("[")):
		return nil, nil, nil, "a batch of GraphQL requests is not allowed"
	}
	var env envelope
	var vars map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if !envelopeKeys(trimmed) || dec.Decode(&env) != nil || env.Query == "" || !errors.Is(dec.Decode(&struct{}{}), io.EOF) ||
		(len(env.Variables) > 0 && json.Unmarshal(env.Variables, &vars) != nil) {
		return nil, nil, nil, "the GraphQL envelope must be one object of query, variables and operationName"
	}
	doc, err := parser.ParseQuery(&ast.Source{Input: env.Query})
	if err != nil {
		return nil, nil, nil, "the GraphQL document does not parse"
	}
	if len(doc.Operations) != 1 {
		return nil, nil, nil, "a GraphQL request must hold one operation"
	}
	return doc.Operations[0], doc, vars, ""
}

// envelopeKeys is true when each key of the object is query, variables or operationName, written so and once. Go
// reads a key in any case and keeps the last copy, so a server that reads another copy would run a query the judge
// never saw.
func envelopeKeys(body []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] || !slices.Contains([]string{"query", "variables", "operationName"}, key) {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return false
		}
	}
	return true
}

// judgeQuery says why a query's root fields reach past the task's repositories, empty when they do not. A field
// such as nodes or organization reaches any repository by id, URL or listing, so only these pass, a search only
// when its repo: qualifiers keep it to the task's repositories, and a node only by an id that guardNodes looks up.
func judgeQuery(fields []*ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage, pol *domain.Policy) string {
	for _, f := range fields {
		if detail := judgeRoot(f, op, vars, pol); detail != "" {
			return detail
		}
	}
	return ""
}

func judgeRoot(f *ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage, pol *domain.Policy) string {
	switch f.Name {
	case "viewer", "rateLimit", "__type", "__schema", "__typename":
		return ""
	case "node":
		if _, ok := argString(f, "id", op, vars); !ok {
			return "query node names its id by a value the judge cannot read"
		}
		return ""
	case "repository":
		return judgeRepository(f, op, vars, pol)
	case "search":
		if q, ok := argString(f, "query", op, vars); !ok || !searchScoped(q, pol) {
			return domain.SearchOffRepos
		}
		return ""
	}
	return "query " + f.Name + " is not allowed: a task's queries read only repository, search by repo:, viewer, rateLimit and the schema"
}

func judgeRepository(f *ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage, pol *domain.Policy) string {
	owner, okOwner := argString(f, "owner", op, vars)
	name, okName := argString(f, "name", op, vars)
	if !okOwner || !okName {
		return "query repository names its owner or name by a value the judge cannot read"
	}
	if path := owner + "/" + name; !readable(path, pol) {
		return domain.QueryOffRepos(path)
	}
	return ""
}

func readable(path string, pol *domain.Policy) bool {
	_, listed := pol.Lists(path)
	return listed || strings.EqualFold(path, string(pol.Repo.Path))
}

// searchScoped needs a readable repo: outside any group and refuses any foreign or excluded repo:, owner qualifier
// or OR outside a group, since each would let another repository match beside the readable one.
func searchScoped(q string, pol *domain.Policy) bool {
	terms, ok := searchTerms(q)
	depth, repos := 0, 0
	for i, term := range terms {
		depth += groupStep[term]
		repo, fine := qualifier(terms, i, pol)
		if !fine || depth < 0 || (term == "OR" && depth == 0) {
			return false
		}
		if repo && depth == 0 {
			repos++
		}
	}
	return ok && depth == 0 && repos > 0
}

var groupStep = map[string]int{"(": 1, ")": -1}

// qualifier says whether terms[i] is a repo: qualifier and whether it keeps the search to readable repositories.
func qualifier(terms []string, i int, pol *domain.Policy) (repo, fine bool) {
	key, val, _ := strings.Cut(terms[i], ":")
	switch strings.ToLower(strings.TrimPrefix(key, "-")) {
	case "org", "user", "owner":
		return false, false
	case "repo":
		negated := strings.HasPrefix(key, "-") || (i > 0 && terms[i-1] == "NOT")
		return true, !negated && readable(strings.Trim(val, "\""), pol)
	}
	return false, true
}

// searchTerms splits q as GitHub does: a quoted phrase is one term, so a repo: inside it is no qualifier.
func searchTerms(q string) ([]string, bool) {
	var terms []string
	quoted := false
	start := -1
	flush := func(end int) {
		if start >= 0 {
			terms = append(terms, q[start:end])
		}
		start = -1
	}
	for i, r := range q {
		switch {
		case r == '"':
			quoted = !quoted
		case quoted:
		case unicode.IsSpace(r):
			flush(i)
			continue
		case r == '(' || r == ')':
			flush(i)
			terms = append(terms, string(r))
			continue
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(q))
	return terms, !quoted
}

// argString is the string the field's one argument called name holds, written in the document or read from the
// request's variables, falling back to the variable's default as GraphQL does.
func argString(f *ast.Field, name string, op *ast.OperationDefinition, vars map[string]json.RawMessage) (string, bool) {
	var arg *ast.Argument
	for _, a := range f.Arguments {
		if a.Name != name {
			continue
		}
		if arg != nil {
			return "", false
		}
		arg = a
	}
	return argValue(arg, op, vars)
}

func argValue(arg *ast.Argument, op *ast.OperationDefinition, vars map[string]json.RawMessage) (string, bool) {
	if arg == nil || arg.Value == nil || arg.Value.Kind != ast.Variable {
		return literal(arg)
	}
	if raw, ok := vars[arg.Value.Raw]; ok {
		var s *string
		if json.Unmarshal(raw, &s) != nil || s == nil {
			return "", false
		}
		return *s, true
	}
	if def := op.VariableDefinitions.ForName(arg.Value.Raw); def != nil {
		return literal(&ast.Argument{Value: def.DefaultValue})
	}
	return "", false
}

func literal(arg *ast.Argument) (string, bool) {
	if arg == nil || arg.Value == nil || (arg.Value.Kind != ast.StringValue && arg.Value.Kind != ast.BlockValue) {
		return "", false
	}
	return arg.Value.Raw, true
}

// rootFields lists the fields at the root of set, with its fragments expanded. seen holds the named fragments
// being expanded, so a cycle is refused.
func rootFields(doc *ast.QueryDocument, set ast.SelectionSet, seen map[string]bool) ([]*ast.Field, error) {
	var out []*ast.Field
	for _, sel := range set {
		if f, ok := sel.(*ast.Field); ok {
			out = append(out, f)
			continue
		}
		more, err := fragmentFields(doc, sel, seen)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// fragmentFields lists the root fields an inline fragment or a fragment spread selects.
func fragmentFields(doc *ast.QueryDocument, sel ast.Selection, seen map[string]bool) ([]*ast.Field, error) {
	switch s := sel.(type) {
	case *ast.InlineFragment:
		return rootFields(doc, s.SelectionSet, seen)
	case *ast.FragmentSpread:
		frag := doc.Fragments.ForName(s.Name)
		if frag == nil || seen[s.Name] {
			return nil, fmt.Errorf("fragment %s is unknown or spreads itself", s.Name)
		}
		seen[s.Name] = true
		defer delete(seen, s.Name)
		return rootFields(doc, frag.SelectionSet, seen)
	}
	return nil, errors.New("a selection the judge does not know")
}

// merges is true for a mutation that merges, by its name or as a merge queue entry.
func merges(field string) bool {
	return strings.Contains(strings.ToLower(field), "merge") || field == "enqueuePullRequest"
}
