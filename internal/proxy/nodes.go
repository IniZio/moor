package proxy

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// nodeOffRepos is the detail of a refused node query.
const nodeOffRepos = "query node reads only a pull request of the task's repositories"

// guardForge refuses what guardPullEdit or guardNodes refuses.
func (p *Proxy) guardForge(in passed, gql []byte) *http.Response {
	if refused := p.guardPullEdit(in, gql); refused != nil {
		return refused
	}
	return p.guardNodes(in, gql)
}

// guardNodes refuses a query to GitHub's API whose node field names anything but a pull request of a repository the
// task may read, as a lookup of its id answers. gh pr checks reads a pull request's checks by its node id. It fails
// closed.
func (p *Proxy) guardNodes(in passed, gql []byte) *http.Response {
	if in.host != githubAPI || gql == nil {
		return nil
	}
	for _, id := range queryNodes(gql) {
		if !p.readableNode(in, id) {
			return p.refuse(in.r, in.pol, in.host, in.port, verdict{reason: domain.DenyGraphQL, detail: nodeOffRepos, rule: in.v.pass.Name})
		}
	}
	return nil
}

// queryNodes lists the ids the node fields at the root of a query name.
func queryNodes(body []byte) []string {
	op, doc, vars, why := readOperation(body)
	if why != "" || op.Operation != ast.Query {
		return nil
	}
	fields, err := rootFields(doc, op.SelectionSet, map[string]bool{})
	if err != nil {
		return nil
	}
	var ids []string
	for _, f := range fields {
		if f.Name == "node" {
			id, _ := argString(f, "id", op, vars)
			ids = append(ids, id)
		}
	}
	return ids
}

// readableNode is true when id is a pull request on GitHub of a repository the task may read.
func (p *Proxy) readableNode(in passed, id string) bool {
	address, err := p.pullAddress(in, id)
	if err != nil {
		if !errors.Is(err, errNotPull) {
			p.cfg.Log.Warn("node lookup", "err", err)
		}
		return false
	}
	u, err := url.Parse(address)
	if err != nil || !strings.EqualFold(u.Host, githubWeb) {
		return false
	}
	segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	return len(segs) == 4 && segs[2] == "pull" && readable(segs[0]+"/"+segs[1], in.pol)
}
