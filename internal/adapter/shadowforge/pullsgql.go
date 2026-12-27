package shadowforge

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// graphql answers createPullRequest, addComment and addPullRequestReview on the shadow, and a query of a shadow pull
// request by number. It refuses every other mutation and hands every other query to the real API.
func (f *Forge) graphql(r *http.Request, body []byte) (any, error) {
	var in struct {
		Query     string
		Variables map[string]any
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, errPass
	}
	g, ok := parseGQL(in.Query, in.Variables)
	if !ok {
		return nil, errPass
	}
	mutation := g.op == ast.Mutation
	hit := mutation
	root := f.queries(r.Context(), &hit)
	if hit {
		root = f.mutations(r)
	}
	for _, name := range g.rootNames() {
		if _, ok := root[name]; !ok && mutation {
			return nil, unsimulated("the GraphQL mutation " + name)
		} else if !ok {
			return nil, errPass
		}
	}
	data, err := g.project(root, g.root)
	if err == nil && !hit {
		err = errPass
	}
	return map[string]any{"data": data}, err
}

// queries answers repository(owner, name).pullRequest(number) and node(id) for a shadow pull request, and sets hit when
// it does. Both roots give the pull request the same node.
func (f *Forge) queries(ctx context.Context, hit *bool) map[string]any {
	answer := func(p *pull, ok bool) (any, error) {
		if !ok {
			return nil, errPass
		}
		*hit = true
		return f.node(ctx, p)
	}
	return map[string]any{
		"repository": resolver(func(a map[string]any) (any, error) {
			if !strings.EqualFold(str(a["owner"])+"/"+str(a["name"]), f.repo) {
				return nil, errPass
			}
			return map[string]any{"pullRequest": resolver(func(a map[string]any) (any, error) {
				p, ok := f.pulls[num(a["number"])]
				return answer(p, ok)
			})}, nil
		}),
		"node": resolver(func(a map[string]any) (any, error) {
			p, ok := f.pullByID(str(a["id"]))
			return answer(p, ok)
		}),
	}
}

// pullByID is the pull request the Try opened with node id, as nodeID names it.
func (f *Forge) pullByID(id string) (*pull, bool) {
	n, ok := strings.CutPrefix(id, domain.ShadowPullPrefix)
	if !ok {
		return nil, false
	}
	i, err := strconv.Atoi(n)
	p, found := f.pulls[i]
	return p, err == nil && found
}

// mutations are the writes the shadow keeps.
func (f *Forge) mutations(r *http.Request) map[string]any {
	return writes(f, map[string]any{
		"createPullRequest": resolver(func(a map[string]any) (any, error) {
			p, err := f.open(r, input(a, "title"), input(a, "headRefName"), input(a, "baseRefName"), input(a, "body"))
			if err != nil {
				return nil, err
			}
			node, err := f.node(r.Context(), p)
			return map[string]any{"pullRequest": node}, err
		}),
		"addComment": resolver(func(a map[string]any) (any, error) {
			p, err := f.byID(input(a, "subjectId"), "addComment")
			if err != nil {
				return nil, err
			}
			return map[string]any{"commentEdge": map[string]any{"node": f.gqlNote(p, f.add(p, false, input(a, "body"), ""))}}, nil
		}),
		"addPullRequestReview": resolver(func(a map[string]any) (any, error) {
			p, err := f.byID(input(a, "pullRequestId"), "addPullRequestReview")
			if err != nil {
				return nil, err
			}
			return map[string]any{"pullRequestReview": f.gqlNote(p, f.add(p, true, input(a, "body"), input(a, "event")))}, nil
		}),
	})
}

// writes makes each resolver of m refuse a task that has no pull request write, before it reads the call.
func writes(f *Forge, m map[string]any) map[string]any {
	for name, r := range m {
		m[name] = resolver(func(a map[string]any) (any, error) {
			if err := f.mayWrite(""); err != nil {
				return nil, err
			}
			return r.(resolver)(a)
		})
	}
	return m
}

func (f *Forge) byID(id, call string) (*pull, error) {
	if p, ok := f.pullByID(id); ok {
		return p, nil
	}
	return nil, unsimulated("the GraphQL mutation " + call + " on a pull request the Try did not open")
}

func input(a map[string]any, key string) string {
	m, _ := a["input"].(map[string]any)
	return str(m[key])
}

// num reads a GraphQL integer: a literal is an int64, a variable from JSON a float64.
func num(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func str(v any) string { s, _ := v.(string); return s }

// node is the pull request as GraphQL's PullRequest answers it.
func (f *Forge) node(ctx context.Context, p *pull) (map[string]any, error) {
	rest, err := f.rest(ctx, p)
	if err != nil {
		return nil, err
	}
	count, err := f.git.out(ctx, "rev-list", "--count", "refs/heads/"+p.base+".."+p.sha)
	if err != nil {
		return nil, err
	}
	commits, _ := strconv.Atoi(strings.TrimSpace(count))
	notes := func(list []note) map[string]any {
		nodes := []map[string]any{}
		for _, c := range list {
			nodes = append(nodes, f.gqlNote(p, c))
		}
		return map[string]any{"nodes": nodes, "totalCount": len(nodes), "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}
	}
	owner, name, _ := strings.Cut(f.repo, "/")
	return map[string]any{
		"__typename": "PullRequest", "id": nodeID(p.number), "number": p.number, "title": p.title, "body": p.body,
		"url": f.url(p), "state": "OPEN", "isDraft": false, "createdAt": p.created, "author": map[string]any{"__typename": "Bot", "login": author},
		"baseRefName": p.base, "headRefName": p.head, "headRefOid": p.sha, "additions": rest["additions"], "deletions": rest["deletions"],
		"changedFiles": rest["changed_files"], "mergeable": "MERGEABLE", "maintainerCanModify": false, "isCrossRepository": false,
		"headRepositoryOwner": map[string]any{"login": owner}, "headRepository": map[string]any{"name": name, "nameWithOwner": f.repo},
		"commits": map[string]any{"totalCount": commits, "nodes": []map[string]any{{"commit": map[string]any{"oid": p.sha, "statusCheckRollup": nil}}}}, "comments": notes(p.comments), "reviews": notes(p.reviews),
		"labels": notes(nil), "assignees": notes(nil), "reviewRequests": notes(nil), "reactionGroups": []map[string]any{},
	}, nil
}

func (f *Forge) gqlNote(p *pull, c note) map[string]any {
	return map[string]any{
		"id": "SHADOW_NOTE_" + strconv.FormatInt(c.id, 10), "author": map[string]any{"__typename": "Bot", "login": author}, "authorAssociation": "NONE",
		"body": c.body, "createdAt": c.at, "submittedAt": c.at, "state": c.state, "url": f.restNote(p, c)["html_url"],
		"includesCreatedEdit": false, "isMinimized": false, "minimizedReason": "", "viewerDidAuthor": true,
		"reactionGroups": []map[string]any{}, "commit": map[string]any{"oid": p.sha},
	}
}
