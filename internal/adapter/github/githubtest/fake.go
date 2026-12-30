// Package githubtest is a GitHub that speaks the few endpoints the adapter calls: the App's installation lookup, the
// installation token, the App's installations and their repositories, a repository, a pull request, its comments, and a collaborator's permission. It checks nothing about who
// asks and keeps a record of every call, so a test can say what the adapter did. A test never reaches the real API.
package githubtest

import (
	"cmp"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/storage/memory"
)

// PullRequest is what the fake serves for GET /repos/{owner}/{repo}/pulls/{number}.
type PullRequest struct {
	Repo   string
	Number int
	Title  string
	Body   string
	Author string
	SHA    string
	Branch string
	Draft  bool
	// Fork is the repository the head lives on when it is a fork, empty for the pull request's own repository.
	Fork string
}

// Comment is a comment on a pull request, as the fake keeps it.
type Comment struct {
	ID     int64
	Repo   string
	Number int
	Body   string
	// Author is the login that wrote it; the App's when the request was made with an installation token.
	Author string
	At     time.Time
	// OnIssue is true for a comment on a plain issue, which the fake keeps beside those on pull requests.
	OnIssue bool
}

// Call is one request the fake served.
type Call struct{ Method, Path string }

// TokenRequest is what one request for an installation token asked for.
type TokenRequest struct {
	Installation string
	Repositories []string          `json:"repositories"`
	Permissions  map[string]string `json:"permissions"`
}

// Fake is the fake GitHub. Make it with New, and give the adapter URL().
type Fake struct {
	srv *httptest.Server

	mu          sync.Mutex
	prs         map[string]PullRequest
	comments    []Comment
	reviews     []ReviewComment
	reactions   []Reaction
	calls       []Call
	tokens      []TokenRequest
	permissions map[string]string
	branches    map[string]string
	trees       map[string]Tree
	files       map[string]string
	failPosts   int
	outage      Outage
	nextID      int64
	uninstalled map[string]bool
	granted     map[string]string
	repoTokens  map[string]string
	installs    []install
	listFailure *listFailure
	appSlug     string
	appName     string
	id          *identity
	heads       map[string]map[string]*head
	protected   map[string]bool
	written     []Written
	opened      []PullRequest
	issues      map[string]string
	private     map[string]bool
	checks      []CheckRun
	denyChecks  bool
	holdCreate  *Hold
	git         gitData
}

// New starts the fake. Close stops it.
func New() *Fake {
	f := &Fake{prs: map[string]PullRequest{}, permissions: map[string]string{}, branches: map[string]string{}, trees: map[string]Tree{}, files: map[string]string{}, nextID: 1000, git: gitData{repos: map[string]*memory.Storage{}}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// NewForTest starts the fake and stops it when the test ends.
func NewForTest(t *testing.T) *Fake {
	t.Helper()
	f := New()
	t.Cleanup(f.Close)
	return f
}

func (f *Fake) Close()      { f.srv.Close() }
func (f *Fake) URL() string { return f.srv.URL }

// AddPullRequest makes a pull request that GET can read.
func (f *Fake) AddPullRequest(pr PullRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs[key(pr.Repo, pr.Number)] = pr
}

// SetPermission sets a user's role on a repository: admin, maintain, write, triage, read or none. The permission the API
// shows is the legacy one, with maintain as write and triage as read, and role_name keeps the role.
func (f *Fake) SetPermission(repo, user, level string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.permissions[repo+"/"+user] = level
}

// SetPrivate makes repo private: a read of it with no token answers 404, as GitHub's does.
func (f *Fake) SetPrivate(repo string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.private == nil {
		f.private = map[string]bool{}
	}
	f.private[strings.ToLower(repo)] = true
}

// Uninstall makes the App not installed on owner, so its repositories' installation lookups answer 404.
func (f *Fake) Uninstall(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.uninstalled == nil {
		f.uninstalled = map[string]bool{}
	}
	f.uninstalled[strings.ToLower(owner)] = true
}

// Grant limits the installation's permissions, which its lookup shows; a token request asking for more answers 422.
func (f *Fake) Grant(perms map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.granted = perms
}

// asked are the permissions an installation shows when Grant set none: those moor asks of an organisation, which leave
// Issues at read. It holds no commit statuses and no Dependabot alerts, and a token request that names one answers 422.
var asked = map[string]string{"contents": "write", "pull_requests": "write", "checks": "write", "issues": "read", "metadata": "read"}

func (f *Fake) installationPermissions() map[string]string {
	if f.granted == nil {
		return asked
	}
	return f.granted
}

// FailPosts makes the next n requests that create or edit a comment fail with a server error.
func (f *Fake) FailPosts(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failPosts = n
}

// Comments lists the comments as they stand.
func (f *Fake) Comments() []Comment {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Comment(nil), f.comments...)
}

// Calls lists the requests served, oldest first.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

// Count tells how many requests had this method and a path ending as given by suffix.
func (f *Fake) Count(method, pathPrefix string) int {
	n := 0
	for _, c := range f.Calls() {
		if c.Method == method && strings.HasPrefix(c.Path, pathPrefix) {
			n++
		}
	}
	return n
}

func key(repo string, n int) string { return strings.ToLower(repo) + "#" + strconv.Itoa(n) }

// routed serves the installation listings, the user authorization and git push, which have routes of their own.
func (f *Fake) routed(w http.ResponseWriter, r *http.Request, parts []string) bool {
	return f.listRoute(w, r) || f.serveIdentity(w, r, parts) || f.pushRoute(w, r, parts)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.waitIfHeld(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, Call{r.Method, r.URL.Path})
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if f.routed(w, r, parts) {
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/_fake/comments":
		reply(w, http.StatusOK, f.comments)
	case r.Method == http.MethodGet && r.URL.Path == "/_fake/calls":
		reply(w, http.StatusOK, f.calls)
	case r.Method == http.MethodGet && r.URL.Path == "/_fake/tokens":
		reply(w, http.StatusOK, f.tokens)
	case r.Method == http.MethodPost && len(parts) == 4 && parts[0] == "app" && parts[3] == "access_tokens":
		f.token(w, r, parts[2])
	case r.Method == http.MethodGet && len(parts) == 4 && parts[0] == "repos" && parts[3] == "installation":
		if f.uninstalled[strings.ToLower(parts[1])] {
			reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		reply(w, http.StatusOK, map[string]any{"id": 4242, "permissions": f.installationPermissions()})
	case len(parts) >= 3 && parts[0] == "repos":
		f.repoRoute(w, r, parts[1]+"/"+parts[2], parts[3:])
	default:
		http.NotFound(w, r)
	}
}

// TokenRequests lists the installation token requests, oldest first.
func (f *Fake) TokenRequests() []TokenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]TokenRequest(nil), f.tokens...)
}

func (f *Fake) token(w http.ResponseWriter, r *http.Request, installation string) {
	req := TokenRequest{Installation: installation}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
			return
		}
	}
	f.tokens = append(f.tokens, req)
	if !f.grants(req.Permissions) {
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "The permissions requested are not granted to this installation."})
		return
	}
	token := TokenFor(installation, req.Repositories)
	if t, ok := f.repoTokens[strings.Join(req.Repositories, ",")]; ok {
		token = t
	}
	reply(w, http.StatusCreated, map[string]any{"token": token, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
}

// grants is true when every permission a token request names is one the installation holds, at that level or a higher one.
// GitHub's documentation says "The installation access token cannot be granted permissions that the app was not
// granted", and answers 422 to a request that asks one. A request that names none gets all the installation holds.
func (f *Fake) grants(asked map[string]string) bool {
	held := f.installationPermissions()
	for name, level := range asked {
		has, ok := held[name]
		if !ok || (level == "write" && has != "write") {
			return false
		}
	}
	return true
}

// TokenFor is the token the fake mints: fake-token-<installation> for one limited to repositories, and
// fake-app-token-<installation> for one that is not, so a test can tell from the value which kind went on the wire.
func TokenFor(installation string, repositories []string) string {
	if len(repositories) == 0 {
		return "fake-app-token-" + installation
	}
	return "fake-token-" + installation
}

// SetRepoToken makes a token limited to the one repository name the given token, so a test can tell it on the wire.
func (f *Fake) SetRepoToken(name, token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.repoTokens == nil {
		f.repoTokens = map[string]string{}
	}
	f.repoTokens[name] = token
}

// SetDefaultBranch names the repository's default branch, which is main until it is set.
func (f *Fake) SetDefaultBranch(repo, branch string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branches[strings.ToLower(repo)] = branch
}

// Tree is the head commit of a repository's default branch and its files there, path to blob id. Truncated makes the
// fake answer as GitHub does for a tree too large for one answer.
type Tree struct {
	Commit    string
	Files     map[string]string
	Truncated bool
}

// SetTree names the head commit and files of the repository's default branch.
func (f *Fake) SetTree(repo string, tree Tree) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trees[strings.ToLower(repo)] = tree
}

// SetFile makes the contents API serve text as the file at path of the repository at the commit ref.
func (f *Fake) SetFile(repo, ref, path, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[strings.ToLower(repo)+"@"+ref+"/"+path] = text
}

// fileRoute serves the contents API: a file SetFile made, else the file on the branch ref names, or 404.
func (f *Fake) fileRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	if r.Method != http.MethodGet || len(rest) < 2 || rest[0] != "contents" {
		return false
	}
	path := strings.Join(rest[1:], "/")
	ref := r.URL.Query().Get("ref")
	text, ok := f.files[strings.ToLower(repo)+"@"+ref+"/"+path]
	if h := f.branchHead(repo, cmp.Or(ref, f.defaultBranch(repo)), false); !ok && h != nil {
		text, ok = h.files[path]
	}
	if !ok {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return true
	}
	reply(w, http.StatusOK, map[string]any{"type": "file", "path": path, "sha": BlobOf(text), "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
	return true
}

// gitRoute serves a collaborator's permission and, for a repository with a tree, its head, branch and tree.
func (f *Fake) gitRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	tree, ok := f.trees[strings.ToLower(repo)]
	switch {
	case r.Method != http.MethodGet:
		return false
	case len(rest) == 3 && rest[0] == "collaborators" && rest[2] == "permission":
		reply(w, http.StatusOK, collaboratorDoc(rest[1], cmp.Or(f.permissions[repo+"/"+rest[1]], "none")))
	case !ok:
		return false
	case len(rest) == 2 && rest[0] == "commits" && rest[1] == "HEAD":
		w.Header().Set("Content-Type", "application/vnd.github.sha")
		_, _ = w.Write([]byte(tree.Commit))
	case len(rest) == 2 && rest[0] == "branches":
		reply(w, http.StatusOK, map[string]any{"name": rest[1], "commit": map[string]any{"sha": tree.Commit}})
	case len(rest) == 3 && rest[0] == "git" && rest[1] == "trees" && rest[2] == tree.Commit:
		entries := []map[string]any{{"path": "src", "type": "tree", "sha": "t0"}}
		for p, blob := range tree.Files {
			entries = append(entries, map[string]any{"path": p, "type": "blob", "sha": blob})
		}
		reply(w, http.StatusOK, map[string]any{"sha": tree.Commit, "tree": entries, "truncated": tree.Truncated})
	default:
		return false
	}
	return true
}

func (f *Fake) repoRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) {
	f.noteRefWrite(r, rest)
	if f.writeRoute(w, r, repo, rest) || f.fileRoute(w, r, repo, rest) || f.gitRoute(w, r, repo, rest) || f.checkRoute(w, r, repo, rest) || f.commentRoute(w, r, repo, rest) {
		return
	}
	switch {
	case r.Method == http.MethodGet && len(rest) == 0:
		f.repoRead(w, r, repo)
	case r.Method == http.MethodGet && len(rest) == 2 && rest[0] == "pulls":
		n, _ := strconv.Atoi(rest[1])
		f.pull(w, repo, n)
	case r.Method == http.MethodGet && len(rest) >= 1 && len(rest) <= 2 && rest[0] == "issues":
		f.issueRead(w, repo, rest[1:])
	default:
		http.NotFound(w, r)
	}
}

// repoRead answers a read of repo, as not found to a caller with no token when repo is private.
func (f *Fake) repoRead(w http.ResponseWriter, r *http.Request, repo string) {
	private := f.private[strings.ToLower(repo)]
	if private && r.Header.Get("Authorization") == "" {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	branch, ok := f.branches[strings.ToLower(repo)]
	if !ok {
		branch = "main"
	}
	reply(w, http.StatusOK, map[string]any{"full_name": repo, "default_branch": branch, "private": private, "html_url": "https://github.com/" + repo})
}

func (f *Fake) pull(w http.ResponseWriter, repo string, n int) {
	pr, ok := f.prs[key(repo, n)]
	if !ok {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"number": pr.Number, "title": pr.Title, "body": pr.Body, "state": "open", "draft": pr.Draft,
		"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", pr.Repo, pr.Number),
		"user":     simpleUser(pr.Author),
		"head":     map[string]any{"sha": pr.SHA, "ref": pr.Branch, "repo": map[string]any{"full_name": cmp.Or(pr.Fork, pr.Repo)}},
		"base":     map[string]any{"ref": "main", "repo": map[string]any{"full_name": pr.Repo, "html_url": "https://github.com/" + pr.Repo}},
	})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// NewKey returns the PEM of a throwaway RSA key. It is for the fake only. Making a 2048-bit key takes a tenth of a
// second of a core and more under load, and a test that wants a key wants no particular one, so the process
// makes one and every caller gets a copy of it.
func NewKey() ([]byte, error) {
	pemBytes, err := throwawayKey()
	return slices.Clone(pemBytes), err
}

var throwawayKey = sync.OnceValues(func() ([]byte, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate a key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}), nil
})

// WriteKey makes a throwaway RSA key in dir and returns the path of its PEM file. It is for the fake only.
func WriteKey(dir string) (string, error) {
	pemBytes, err := NewKey()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "app-key.pem")
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		return "", fmt.Errorf("write the key: %w", err)
	}
	return path, nil
}
