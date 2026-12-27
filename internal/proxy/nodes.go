package proxy

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// guardForge refuses what guardPullEdit or guardNodes refuses.
func (p *Proxy) guardForge(in passed, gql []byte) *http.Response {
	if refused := p.guardPullEdit(in, gql); refused != nil {
		return refused
	}
	return p.guardNodes(in, gql)
}

// guardNodes refuses a query to GitHub's API whose node field names anything but a pull request of a repository the
// task may read or one the Try opened, as a lookup of its id answers. gh pr checks reads a pull request's checks by its node id. It fails
// closed.
func (p *Proxy) guardNodes(in passed, gql []byte) *http.Response {
	if in.host != githubAPI || gql == nil {
		return nil
	}
	for _, id := range queryNodes(gql) {
		if detail := p.nodeRefusal(in, id); detail != "" {
			return p.refuse(in.r, in.pol, in.host, in.port, verdict{reason: domain.DenyGraphQL, detail: detail, rule: in.v.pass.Name})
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

// nodeRefusal says why id may not pass, empty when it is a pull request on GitHub of a repository the task may read, or
// one the Try's own copy opened. A lookup that failed or ran out of time is refused as unasked, never passed. A pull request's repository does not
// change, so an answer stays in pullAddress's memory for the task's life and a failure does not.
func (p *Proxy) nodeRefusal(in passed, id string) string {
	address, err := p.pullAddress(in, id)
	switch {
	case errors.Is(err, errNotPull):
		return domain.NodeOffRepos
	case err != nil:
		p.cfg.Log.Warn("node lookup", "err", err)
		return domain.NodeUnasked
	}
	if in.v.copy != nil && strings.HasPrefix(id, domain.ShadowPullPrefix) {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil || !strings.EqualFold(u.Host, githubWeb) {
		return domain.NodeOffRepos
	}
	segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(segs) == 4 && segs[2] == "pull" && readable(segs[0]+"/"+segs[1], in.pol) {
		return ""
	}
	return domain.NodeOffRepos
}
