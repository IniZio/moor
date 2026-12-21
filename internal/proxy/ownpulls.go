package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/elazarl/goproxy"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// closeOwnMessage is the advice a close or reopen of another's pull request meets.
const closeOwnMessage = "A task closes only pull requests that moor opened on this repository. " +
	"Leave this one open and say so on your page."

// stateMutations change a pull request's state: true always, false only when the input sets state.
var stateMutations = map[string]bool{"closePullRequest": true, "reopenPullRequest": true, "updatePullRequest": false}

// stateTargets lists the node ids of the pull requests whose state a GraphQL mutation the judge passed changes. field
// names a mutation whose target the request does not let the proxy read.
func stateTargets(body []byte) (ids []string, field string) {
	op, doc, vars, why := readOperation(body)
	if why != "" || op.Operation != ast.Mutation {
		return nil, ""
	}
	fields, err := rootFields(doc, op.SelectionSet, map[string]bool{})
	if err != nil {
		return nil, ""
	}
	for _, f := range fields {
		id, ok := stateTarget(f, op, vars)
		if !ok {
			return nil, f.Name
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, ""
}

// stateTarget is the node id of the pull request whose state the field changes, empty when it changes none.
func stateTarget(f *ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage) (string, bool) {
	always, listed := stateMutations[f.Name]
	if !listed {
		return "", true
	}
	in, ok := inputObject(f, op, vars)
	if !ok {
		return "", false
	}
	if _, sets := in["state"]; !always && !sets {
		return "", true
	}
	id, _ := in["pullRequestId"].(string)
	return id, id != ""
}

// inputObject is the field's one input argument as the server reads it, written inline or given as a variable.
func inputObject(f *ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage) (map[string]any, bool) {
	var arg *ast.Argument
	for _, a := range f.Arguments {
		if a.Name != "input" {
			continue
		}
		if arg != nil {
			return nil, false
		}
		arg = a
	}
	if arg == nil {
		return nil, false
	}
	v, ok := valueOf(arg.Value, op, vars)
	in, isObject := v.(map[string]any)
	return in, ok && isObject
}

// valueOf is a document value with its variables filled from the request or their defaults. A variable with neither
// is null, and an object that names a field twice is not read.
func valueOf(v *ast.Value, op *ast.OperationDefinition, vars map[string]json.RawMessage) (any, bool) {
	switch {
	case v == nil || v.Kind == ast.NullValue:
		return nil, true
	case v.Kind == ast.Variable:
		return variableOf(v.Raw, op, vars)
	case v.Kind == ast.ObjectValue || v.Kind == ast.ListValue:
		return compositeOf(v, op, vars)
	}
	return v.Raw, true
}

func variableOf(name string, op *ast.OperationDefinition, vars map[string]json.RawMessage) (any, bool) {
	if raw, ok := vars[name]; ok {
		var out any
		return out, json.Unmarshal(raw, &out) == nil
	}
	if def := op.VariableDefinitions.ForName(name); def != nil {
		return valueOf(def.DefaultValue, op, nil)
	}
	return nil, true
}

func compositeOf(v *ast.Value, op *ast.OperationDefinition, vars map[string]json.RawMessage) (any, bool) {
	object, list := map[string]any{}, []any{}
	for _, c := range v.Children {
		x, ok := valueOf(c.Value, op, vars)
		if _, twice := object[c.Name]; !ok || (twice && v.Kind == ast.ObjectValue) {
			return nil, false
		}
		object[c.Name], list = x, append(list, x)
	}
	if v.Kind == ast.ListValue {
		return list, true
	}
	return object, true
}

// restPull is the address of the pull request PATCH /repos/{owner}/{name}/pulls/{number} edits.
func restPull(method, path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if method != http.MethodPatch || len(parts) != 5 || parts[0] != "repos" || parts[3] != "pulls" {
		return "", false
	}
	return "https://github.com/" + parts[1] + "/" + parts[2] + "/pull/" + parts[4], true
}

// setsState says whether a REST edit's JSON body sets state. ok is false for a body that is not one JSON object.
func setsState(body []byte) (sets, ok bool) {
	if len(bytes.TrimSpace(body)) == 0 {
		return false, true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return false, false
	}
	_, sets = fields["state"]
	return sets, true
}

// owns is true when address names one of own's pull requests: host, owner and name compare without case.
func owns(address string, own []string) bool {
	key, ok := pullKey(address)
	return ok && slices.ContainsFunc(own, func(o string) bool { k, ok := pullKey(o); return ok && k == key })
}

func pullKey(address string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return "", false
	}
	segs := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(segs) != 4 || segs[0] == "" || segs[1] == "" || segs[2] != "pull" {
		return "", false
	}
	n, err := strconv.Atoi(segs[3])
	if err != nil || n < 1 {
		return "", false
	}
	return strings.ToLower(u.Host+"/"+segs[0]+"/"+segs[1]) + "/" + strconv.Itoa(n), true
}

// passed is a request the rules passed, as the proxy sends it on: what a lookup on its behalf carries.
type passed struct {
	ctx  *goproxy.ProxyCtx
	r    *http.Request
	pol  *domain.Policy
	host string
	port int
	v    verdict
}

// guardPullState refuses a request to GitHub's API that closes or reopens a pull request neither the task nor an
// earlier moor task opened, whatever the rules say. It fails closed.
func (p *Proxy) guardPullState(in passed, gql []byte) *http.Response {
	if in.host != githubAPI || in.pol.ReadOnly {
		return nil
	}
	targets, detail := p.stateChanged(in, gql)
	own := append(slices.Clone(in.pol.OwnPulls), p.madePulls()...)
	if detail == "" && !slices.ContainsFunc(targets, func(t string) bool { return !owns(t, own) }) {
		return nil
	}
	if detail == "" {
		detail = "the pull request is not one moor opened"
	}
	return p.refuse(in.r, in.pol, in.host, in.port, verdict{reason: domain.DenyPullState, detail: detail, rule: in.v.pass.Name, advice: closeOwnMessage})
}

// stateChanged lists the addresses of the pull requests whose state the request changes. detail says why the proxy
// could not tell.
func (p *Proxy) stateChanged(in passed, gql []byte) ([]string, string) {
	if gql == nil {
		return restStateChanged(in.r)
	}
	ids, field := stateTargets(gql)
	if field != "" {
		return nil, "mutation " + field + " names its pull request by a value the proxy cannot read"
	}
	var out []string
	for _, id := range ids {
		address, err := p.pullAddress(in, id)
		if err != nil {
			p.cfg.Log.Warn("pull request lookup", "err", err)
			return nil, "the proxy could not tell which pull request the mutation changes"
		}
		out = append(out, address)
	}
	return out, ""
}

func restStateChanged(r *http.Request) ([]string, string) {
	address, ok := restPull(r.Method, r.URL.EscapedPath())
	if !ok || r.Body == nil {
		return nil, ""
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxGraphQL+1))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	sets, read := setsState(body)
	switch {
	case err != nil || len(body) > maxGraphQL || !read:
		return nil, "the pull request edit's body is not a JSON object the proxy can read"
	case sets:
		return []string{address}, ""
	}
	return nil, ""
}

// madePulls are the addresses of the pull requests the task opened.
func (p *Proxy) madePulls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, d := range p.made {
		if d.Kind == domain.OutputPullRequest {
			out = append(out, d.URL)
		}
	}
	return out
}

// pullAddress is the address of the pull request with node id: one the task opened, one looked up before, or else as
// GitHub answers with the credential the request itself would carry.
func (p *Proxy) pullAddress(in passed, id string) (string, error) {
	if d, ok := p.madeBy(id); ok {
		return d.URL, nil
	}
	p.mu.Lock()
	address, ok := p.pulls[id]
	p.mu.Unlock()
	if ok {
		return address, nil
	}
	address, err := p.lookupPull(in, id)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.pulls[id] = address
	p.mu.Unlock()
	return address, nil
}

const nodeQuery = `query($id: ID!) { node(id: $id) { __typename ... on PullRequest { url } } }`

var errNotPull = errors.New("the node is not a pull request")

func (p *Proxy) lookupPull(in passed, id string) (string, error) {
	body, err := json.Marshal(map[string]any{"query": nodeQuery, "variables": map[string]string{"id": id}})
	if err != nil {
		return "", fmt.Errorf("lookup body: %w", err)
	}
	req, err := http.NewRequestWithContext(in.r.Context(), http.MethodPost, in.r.URL.Scheme+"://"+in.r.URL.Host+graphQLPath, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("lookup request: %w", err)
	}
	req.Header = in.r.Header.Clone()
	for _, h := range []string{"Accept-Encoding", "Content-Length", "Proxy-Authorization"} {
		req.Header.Del(h)
	}
	req.Header.Set("Content-Type", "application/json")
	req, refused := p.pass(in.ctx, req, in.pol, in.host, in.port, in.v)
	if refused != nil {
		_ = refused.Body.Close()
		return "", fmt.Errorf("lookup credential: %d", refused.StatusCode)
	}
	resp, err := p.roundTrip(req, in.ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("lookup answered %d", resp.StatusCode)
	}
	var a struct {
		Data struct {
			Node *struct {
				Typename string `json:"__typename"`
				URL      string `json:"url"`
			} `json:"node"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&a); err != nil {
		return "", fmt.Errorf("lookup answer: %w", err)
	}
	if n := a.Data.Node; n != nil && n.Typename == "PullRequest" && n.URL != "" {
		return n.URL, nil
	}
	return "", errNotPull
}
