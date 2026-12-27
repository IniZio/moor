package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elazarl/goproxy"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/IniZio/moor/internal/domain"
)

// editOwnMessage is the advice an edit or close of another's pull request meets.
const editOwnMessage = "A task edits or closes only pull requests that moor opened on this repository. " +
	"Leave this one as it is and say so on your page."

// pullEdits change a pull request itself. A comment, a review or a label is no edit: it leaves the pull request's
// own fields alone.
var pullEdits = []string{"closePullRequest", "reopenPullRequest", "updatePullRequest", "markPullRequestReadyForReview", "convertPullRequestToDraft"}

// editTargets lists the node ids of the pull requests a GraphQL mutation the judge passed edits. field names a
// mutation whose target the request does not let the proxy read.
func editTargets(body []byte) (ids []string, field string) {
	op, doc, vars, why := readOperation(body)
	if why != "" || op.Operation != ast.Mutation {
		return nil, ""
	}
	fields, err := rootFields(doc, op.SelectionSet, map[string]bool{})
	if err != nil {
		return nil, ""
	}
	for _, f := range fields {
		id, ok := editTarget(f, op, vars)
		if !ok {
			return nil, f.Name
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, ""
}

// editTarget is the node id of the pull request the field edits, empty when it edits none.
func editTarget(f *ast.Field, op *ast.OperationDefinition, vars map[string]json.RawMessage) (string, bool) {
	if !slices.Contains(pullEdits, f.Name) {
		return "", true
	}
	in, ok := inputObject(f, op, vars)
	if !ok {
		return "", false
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

// restPull is the address of the pull request PATCH /repos/{owner}/{name}/pulls/{number} edits, whatever the body sets.
func restPull(method, path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if method != http.MethodPatch || len(parts) != 5 || parts[0] != "repos" || parts[3] != "pulls" {
		return "", false
	}
	return "https://github.com/" + parts[1] + "/" + parts[2] + "/pull/" + parts[4], true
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

// guardPullEdit refuses a request to GitHub's API that edits, closes or reopens a pull request neither the task nor an
// earlier moor task opened, nor GitHub says the task's own account authored, whatever the rules say. It fails closed.
func (p *Proxy) guardPullEdit(in passed, gql []byte) *http.Response {
	if in.host != githubAPI || measured(in.pol) {
		return nil
	}
	targets, detail := p.editedPulls(in, gql)
	own := append(slices.Clone(in.pol.OwnPulls), p.madePulls()...)
	if detail == "" && !slices.ContainsFunc(targets, func(t string) bool { return !owns(t, own) && !p.authored(in, t) }) {
		return nil
	}
	if detail == "" {
		detail = "the pull request is not one moor opened"
	}
	return p.refuse(in.r, in.pol, in.host, in.port, verdict{reason: domain.DenyPullOwn, detail: detail, rule: in.v.pass.Name, advice: editOwnMessage})
}

// editedPulls lists the addresses of the pull requests the request edits. detail says why the proxy could not tell.
func (p *Proxy) editedPulls(in passed, gql []byte) ([]string, string) {
	if gql == nil {
		return restEdited(in.r)
	}
	ids, field := editTargets(gql)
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

func restEdited(r *http.Request) ([]string, string) {
	if address, ok := restPull(r.Method, r.URL.EscapedPath()); ok {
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
	pull, err := p.lookupPull(in, id)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.pulls[id] = pull.URL
	if key, ok := pullKey(pull.URL); ok {
		p.author[key] = pull.Authored
	}
	p.mu.Unlock()
	return pull.URL, nil
}

// authored is true when GitHub says the account the task's credential acts as authored the pull request at address:
// as the node lookup answered, or else as a lookup by repository and number answers. Anything else is false.
func (p *Proxy) authored(in passed, address string) bool {
	key, ok := pullKey(address)
	if !ok {
		return false
	}
	p.mu.Lock()
	yes, known := p.author[key]
	p.mu.Unlock()
	if known {
		return yes
	}
	segs := strings.Split(key, "/")
	n, _ := strconv.Atoi(segs[3])
	var a struct {
		Data struct {
			Repository *struct {
				PullRequest *pullFacts `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := p.ask(in, numberQuery, map[string]any{"owner": segs[1], "name": segs[2], "number": n}, &a); err != nil {
		p.cfg.Log.Warn("pull request author lookup", "err", err)
		return false
	}
	r := a.Data.Repository
	if r == nil || r.PullRequest == nil {
		return false
	}
	p.mu.Lock()
	p.author[key] = r.PullRequest.Authored
	p.mu.Unlock()
	return r.PullRequest.Authored
}

// pullFacts is what a lookup reads of a pull request. A missing viewerDidAuthor reads as false.
type pullFacts struct {
	URL      string `json:"url"`
	Authored bool   `json:"viewerDidAuthor"`
}

const (
	nodeQuery   = `query($id: ID!) { node(id: $id) { __typename ... on PullRequest { url viewerDidAuthor } } }`
	numberQuery = `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { pullRequest(number: $number) { url viewerDidAuthor } } }`
)

// lookupLimit is the longest a lookup of a pull request may take. A lookup past it fails, and its request is refused.
var lookupLimit = 10 * time.Second

var errNotPull = errors.New("the node is not a pull request")

// lookupTrip sends a lookup the way the request it is for goes: to the Try's copy, or to GitHub with its credential.
func (p *Proxy) lookupTrip(in passed, req *http.Request) (*http.Response, error) {
	if in.v.copy != nil {
		return copyTransport{p: p, c: *in.v.copy, rule: *in.v.pass}.RoundTrip(req)
	}
	req, refused := p.pass(in.ctx, req, in.pol, in.host, in.port, in.v)
	if refused != nil {
		_ = refused.Body.Close()
		return nil, fmt.Errorf("lookup credential: %d", refused.StatusCode)
	}
	return p.roundTrip(req, in.ctx)
}

func (p *Proxy) lookupPull(in passed, id string) (pullFacts, error) {
	var a struct {
		Data struct {
			Node *struct {
				Typename string `json:"__typename"`
				pullFacts
			} `json:"node"`
		} `json:"data"`
	}
	if err := p.ask(in, nodeQuery, map[string]any{"id": id}, &a); err != nil {
		return pullFacts{}, err
	}
	if n := a.Data.Node; n != nil && n.Typename == "PullRequest" && n.URL != "" {
		return n.pullFacts, nil
	}
	return pullFacts{}, errNotPull
}

// ask sends query to GitHub's GraphQL API with the credential the request itself would carry, and reads its answer. A
// request bound for a Try's copy asks the copy, which hands the query to GitHub with the Try's read token.
func (p *Proxy) ask(in passed, query string, vars map[string]any, answer any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return fmt.Errorf("lookup body: %w", err)
	}
	ctx, cancel := context.WithTimeout(in.r.Context(), lookupLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, in.r.URL.Scheme+"://"+in.r.URL.Host+graphQLPath, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("lookup request: %w", err)
	}
	req.Header = in.r.Header.Clone()
	for _, h := range []string{"Accept-Encoding", "Content-Length", "Proxy-Authorization"} {
		req.Header.Del(h)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.lookupTrip(in, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("lookup answered %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(answer); err != nil {
		return fmt.Errorf("lookup answer: %w", err)
	}
	return nil
}
