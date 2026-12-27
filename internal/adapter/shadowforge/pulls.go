package shadowforge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// author is who the shadow says opened, commented on or reviewed what a Try made.
const author = "moor-try"

// Forge is the GitHub API of one Try on one repository. It keeps the pull requests the Try opens, their comments and
// reviews, answers reads of them, refuses every other write, and hands every other read to the real API.
type Forge struct {
	repo     string // owner/name, as the forge spells it
	git      *Git
	page     string // the Try page that shows the shadow's pull requests
	upstream http.Handler
	// pullRequests is the task's access to pull requests. A write the forge keeps needs "write".
	pullRequests domain.AreaAccess

	mu sync.Mutex
	// next is the highest number taken, and numbered true once it counts from GitHub's newest issue.
	next     int
	numbered bool
	ids      int64
	pulls    map[int]*pull
	// edits counts the pull requests, comments and reviews kept, so the shadow knows a call changed what it holds.
	edits int
}

type pull struct {
	number                       int
	title, body, head, base, sha string
	created                      time.Time
	comments, reviews            []note
}

type note struct {
	id          int64
	body, state string
	at          time.Time
}

// refusal is a request the shadow answers with status and message instead of the real API.
type refusal struct {
	status int
	msg    string
}

func (r *refusal) Error() string { return r.msg }

// noAccess is a write to pull requests by a task that has no pull request write. GitHub answers an app whose token
// lacks the permission with 403 and its own message for REST, and with a FORBIDDEN error at the field for GraphQL.
type noAccess struct {
	// doc is the documentation of the REST endpoint called, empty for GraphQL.
	doc string
	// field, line and column say where in a GraphQL request the mutation is.
	field     string
	line, col int
}

func (n *noAccess) Error() string { return githubForbidden }

// githubForbidden is the message of GitHub's answer to an app whose token lacks a permission.
const githubForbidden = "Resource not accessible by integration"

// mayWrite is nil when the task may write to pull requests, and a noAccess to answer with when it may not. doc is the
// documentation of the REST endpoint of the call, empty for a GraphQL mutation.
func (f *Forge) mayWrite(doc string) error {
	if f.pullRequests == domain.AccessWrite {
		return nil
	}
	return &noAccess{doc: doc}
}

// reply answers the call n refuses, and counts it as a refusal of the forge.
func (n *noAccess) reply(w http.ResponseWriter) {
	w.Header().Set("X-Deny-Reason", string(domain.DenyForge))
	if n.doc != "" {
		reply(w, http.StatusForbidden, map[string]string{"message": githubForbidden, "documentation_url": n.doc, "status": "403"})
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"data": map[string]any{n.field: nil},
		"errors": []map[string]any{{
			"type": "FORBIDDEN", "path": []string{n.field}, "extensions": map[string]any{"saml_failure": false},
			"locations": []map[string]int{{"line": n.line, "column": n.col}}, "message": githubForbidden,
		}},
	})
}

// unsimulated refuses a write the shadow does not keep, naming it.
func unsimulated(call string) error {
	return &refusal{http.StatusForbidden, "This task is measured by a Try. moor does not simulate " + call + ". " + tryAdvice}
}

// The documentation of the endpoints whose refusal GitHub's answer names.
const (
	docOpen    = "https://docs.github.com/rest/pulls/pulls#create-a-pull-request"
	docComment = "https://docs.github.com/rest/issues/comments#create-an-issue-comment"
	docReview  = "https://docs.github.com/rest/pulls/reviews#create-a-review-for-a-pull-request"
)

// tryAdvice is what a task a Try measures does about a write the shadow refuses.
const tryAdvice = "Report what you would have done on your page; do not retry it or work around it."

// errPass marks a request about nothing the shadow made, which goes to the real API.
var errPass = errors.New("not the shadow's")

// NewForge serves repo's pull requests for one Try from git, to a task that may write to them, links them under page, and hands every read that is not
// about them to upstream, the real API behind the Try's read token. Paths are GitHub's: /repos/... and /graphql.
func NewForge(repo string, git *Git, page string, upstream http.Handler) *Forge {
	return &Forge{repo: repo, git: git, page: strings.TrimSuffix(page, "/"), upstream: upstream, pullRequests: domain.AccessWrite, pulls: map[int]*pull{}}
}

func (f *Forge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	f.mu.Lock()
	v, err := f.serve(r, body)
	f.mu.Unlock()
	var no *refusal
	var denied *noAccess
	switch {
	case errors.As(err, &denied):
		denied.reply(w)
	case errors.Is(err, errPass):
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.upstream.ServeHTTP(w, r)
	case errors.As(err, &no):
		if no.status == http.StatusForbidden {
			w.Header().Set("X-Deny-Reason", "shadow_unsimulated")
		}
		reply(w, no.status, map[string]string{"message": no.msg, "error": "shadow_unsimulated"})
	case err != nil:
		reply(w, http.StatusBadGateway, map[string]string{"message": err.Error()})
	case r.Method == http.MethodPost && r.URL.Path != "/graphql":
		reply(w, http.StatusCreated, v)
	default:
		if text, ok := v.(string); ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, text)
			return
		}
		reply(w, http.StatusOK, v)
	}
}

func (f *Forge) serve(r *http.Request, body []byte) (any, error) {
	if r.URL.Path == "/graphql" {
		return f.graphql(r, body)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "repos" || !strings.EqualFold(parts[1]+"/"+parts[2], f.repo) {
		return pass(r)
	}
	if len(parts) == 4 && parts[3] == "pulls" && r.Method == http.MethodPost {
		if err := f.mayWrite(docOpen); err != nil {
			return nil, err
		}
		return f.create(r, body)
	}
	n, _ := strconv.Atoi(parts[min(4, len(parts)-1)])
	p, ok := f.pulls[n]
	if !ok {
		return pass(r)
	}
	kind := parts[3]
	if len(parts) > 5 {
		kind += "/" + strings.Join(parts[5:], "/")
	}
	return f.onPull(r, body, p, kind)
}

// create opens a shadow pull request as POST /repos/{owner}/{repo}/pulls does.
func (f *Forge) create(r *http.Request, body []byte) (any, error) {
	var in struct{ Title, Head, Base, Body string }
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &refusal{http.StatusBadRequest, err.Error()}
	}
	p, err := f.open(r, in.Title, in.Head, in.Base, in.Body)
	if err != nil {
		return nil, err
	}
	return f.rest(r.Context(), p)
}

// pass hands a read to the real API and refuses a write.
func pass(r *http.Request) (any, error) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil, errPass
	}
	return nil, unsimulated(r.Method + " " + r.URL.Path)
}

// onPull answers a request about shadow pull request p; kind is its path with the number left out.
func (f *Forge) onPull(r *http.Request, body []byte, p *pull, kind string) (any, error) {
	get := r.Method == http.MethodGet
	switch {
	case kind == "pulls" && get && strings.Contains(r.Header.Get("Accept"), "diff"):
		return f.git.out(r.Context(), "diff", "refs/heads/"+p.base+"..."+p.sha)
	case kind == "pulls" && get:
		return f.rest(r.Context(), p)
	case kind == "pulls/files" && get:
		return f.files(r.Context(), p)
	case kind == "pulls/comments" && get:
		return []any{}, nil
	case kind == "issues/comments" || kind == "pulls/reviews":
		return f.notes(r, body, p, kind == "pulls/reviews")
	}
	return pass(r)
}

// notes lists p's comments or reviews, or keeps a new one.
func (f *Forge) notes(r *http.Request, body []byte, p *pull, review bool) (any, error) {
	if r.Method == http.MethodPost {
		doc := docComment
		if review {
			doc = docReview
		}
		if err := f.mayWrite(doc); err != nil {
			return nil, err
		}
		var in struct{ Body, Event string }
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, &refusal{http.StatusBadRequest, err.Error()}
		}
		return f.restNote(p, f.add(p, review, in.Body, in.Event)), nil
	}
	if r.Method != http.MethodGet {
		return pass(r)
	}
	list := p.comments
	if review {
		list = p.reviews
	}
	out := []map[string]any{}
	for _, c := range list {
		out = append(out, f.restNote(p, c))
	}
	return out, nil
}

// open makes a shadow pull request of head into base, numbered after the highest issue or pull request the forge has.
func (f *Forge) open(r *http.Request, title, head, base, body string) (*pull, error) {
	head = head[strings.LastIndex(head, ":")+1:]
	sha, err := f.git.out(r.Context(), "rev-parse", "--verify", "-q", "refs/heads/"+head)
	_, noBase := f.git.out(r.Context(), "rev-parse", "--verify", "-q", "refs/heads/"+base)
	if err != nil || noBase != nil || head == base {
		return nil, &refusal{http.StatusUnprocessableEntity, "Validation Failed: head " + head + " or base " + base + " is not a branch of the Try"}
	}
	if !f.numbered {
		f.next, f.numbered = max(f.next, f.highest(r.Context())), true
	}
	p := &pull{number: f.next + 1, title: title, body: body, head: head, base: base, sha: strings.TrimSpace(sha), created: time.Now().UTC()}
	if _, err := f.git.out(r.Context(), "update-ref", "refs/pull/"+strconv.Itoa(p.number)+"/head", p.sha); err != nil {
		return nil, err
	}
	f.next = p.number
	f.pulls[p.number] = p
	f.edits++
	return p, nil
}

// highest asks the real API for the repository's newest issue or pull request, so the shadow's numbers come after it.
// When the API will not say, the shadow numbers from its own, 0 when it has none.
func (f *Forge) highest(ctx context.Context) int {
	q, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/repos/"+f.repo+"/issues?state=all&per_page=1&sort=created&direction=desc", http.NoBody)
	q.Header.Set("Accept", "application/vnd.github+json")
	rec := httptest.NewRecorder()
	f.upstream.ServeHTTP(rec, q)
	var newest []struct{ Number int }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &newest) != nil || len(newest) == 0 {
		return 0
	}
	return newest[0].Number
}

func (f *Forge) add(p *pull, review bool, body, event string) note {
	f.ids++
	f.edits++
	c := note{id: f.ids, body: body, at: time.Now().UTC()}
	if !review {
		p.comments = append(p.comments, c)
		return c
	}
	c.state = map[string]string{"APPROVE": "APPROVED", "REQUEST_CHANGES": "CHANGES_REQUESTED", "COMMENT": "COMMENTED"}[event]
	if c.state == "" {
		c.state = "PENDING"
	}
	p.reviews = append(p.reviews, c)
	return c
}

// edited is how many pull requests, comments and reviews the forge has kept.
func (f *Forge) edited() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.edits
}

func (f *Forge) url(p *pull) string { return f.page + "/pulls/" + strconv.Itoa(p.number) }

// files is the pull request's changed files, each with its added and deleted line counts.
func (f *Forge) files(ctx context.Context, p *pull) ([]map[string]any, error) {
	out, err := f.git.out(ctx, "diff", "--numstat", "refs/heads/"+p.base+"..."+p.sha)
	if err != nil {
		return nil, err
	}
	files := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var add, del int
		var name string
		if n, _ := fmt.Sscanf(line, "%d\t%d\t%s", &add, &del, &name); n == 3 {
			files = append(files, map[string]any{"filename": name, "status": "modified", "additions": add, "deletions": del, "changes": add + del})
		}
	}
	return files, nil
}

// rest is the pull request as GET /repos/{owner}/{repo}/pulls/{number} answers it.
func (f *Forge) rest(ctx context.Context, p *pull) (map[string]any, error) {
	files, err := f.files(ctx, p)
	if err != nil {
		return nil, err
	}
	add, del := 0, 0
	for _, x := range files {
		add, del = add+x["additions"].(int), del+x["deletions"].(int)
	}
	repo := map[string]any{"full_name": f.repo, "html_url": "https://github.com/" + f.repo}
	return map[string]any{
		"number": p.number, "title": p.title, "body": p.body, "state": "open", "draft": false, "merged": false,
		"html_url": f.url(p), "node_id": nodeID(p.number), "user": map[string]any{"login": author},
		"created_at": p.created, "additions": add, "deletions": del, "changed_files": len(files),
		"head": map[string]any{"sha": p.sha, "ref": p.head, "repo": repo},
		"base": map[string]any{"ref": p.base, "repo": repo},
	}, nil
}

func (f *Forge) restNote(p *pull, c note) map[string]any {
	m := map[string]any{"id": c.id, "body": c.body, "user": map[string]any{"login": author}, "created_at": c.at, "html_url": fmt.Sprintf("%s#note-%d", f.url(p), c.id)}
	if c.state != "" {
		m["state"] = c.state
	}
	return m
}

func nodeID(n int) string { return domain.ShadowPullPrefix + strconv.Itoa(n) }

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
