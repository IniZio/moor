package githubtest

import (
	"crypto/sha1" //nolint:gosec // git names blobs by SHA-1; the fake names them the same way
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// AppLogin is who writes with a token of the App's installation.
const AppLogin = "moor-app[bot]"

// Written is one file a person committed through the contents API; By is the login of the token that wrote it.
type Written struct {
	Repo, Branch, Path, Text, Message, By string
	Gone                                  bool
}

// head is a branch's commit and its files, path to text.
type head struct {
	commit string
	files  map[string]string
}

// BlobOf is the blob id git gives text, which the contents API answers as a file's sha.
func BlobOf(text string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(text), text)))) //nolint:gosec // git's own name
}

// SetBranchFile puts text at path on the branch, making the branch when it is not there.
func (f *Fake) SetBranchFile(repo, branch, path, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.branchHead(repo, branch, true).files[path] = text
}

// BranchFile reads the text at path on the branch as it stands.
func (f *Fake) BranchFile(repo, branch, path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := f.branchHead(repo, branch, false)
	if h == nil {
		return "", false
	}
	text, ok := h.files[path]
	return text, ok
}

// Protect makes the branch take changes only through a pull request, as a repository rule does.
func (f *Fake) Protect(repo, branch string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.protected == nil {
		f.protected = map[string]bool{}
	}
	f.protected[strings.ToLower(repo)+"@"+branch] = true
}

// Written lists the files people committed, oldest first.
func (f *Fake) Written() []Written {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Written(nil), f.written...)
}

// Opened lists the pull requests people opened, oldest first.
func (f *Fake) Opened() []PullRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]PullRequest(nil), f.opened...)
}

// branchHead finds the branch, or with make starts it empty; a repository's default branch is always there.
func (f *Fake) branchHead(repo, branch string, make bool) *head {
	if f.heads == nil {
		f.heads = map[string]map[string]*head{}
	}
	repo = strings.ToLower(repo)
	if f.heads[repo] == nil {
		f.heads[repo] = map[string]*head{}
	}
	h, ok := f.heads[repo][branch]
	if !ok && (make || branch == f.defaultBranch(repo)) {
		f.nextID++
		h = &head{commit: fmt.Sprintf("c%d", f.nextID), files: map[string]string{}}
		f.heads[repo][branch] = h
	}
	return h
}

func (f *Fake) defaultBranch(repo string) string {
	if b, ok := f.branches[strings.ToLower(repo)]; ok {
		return b
	}
	return "main"
}

// writeRoute serves a person's writes, each checked against their token: a file put through the contents API, a new
// branch, and a new pull request; and a branch's ref.
func (f *Fake) writeRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	switch {
	case (r.Method == http.MethodPut || r.Method == http.MethodDelete) && len(rest) >= 2 && rest[0] == "contents":
		f.putFile(w, r, repo, strings.Join(rest[1:], "/"))
	case r.Method == http.MethodGet && len(rest) >= 4 && rest[0] == "git" && rest[1] == "ref" && rest[2] == "heads":
		h := f.branchHead(repo, strings.Join(rest[3:], "/"), false)
		if h == nil {
			reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
			return true
		}
		reply(w, http.StatusOK, map[string]any{"ref": "refs/heads/" + strings.Join(rest[3:], "/"), "object": map[string]any{"sha": h.commit, "type": "commit"}})
	case r.Method == http.MethodPost && len(rest) == 2 && rest[0] == "git" && rest[1] == "refs":
		f.createRef(w, r, repo)
	case r.Method == http.MethodPost && len(rest) == 1 && rest[0] == "pulls":
		f.openPull(w, r, repo)
	case r.Method == http.MethodPost && len(rest) == 1 && rest[0] == "merges":
		f.merge(w, r, repo)
	case r.Method == http.MethodDelete && len(rest) >= 4 && rest[0] == "git" && rest[1] == "refs" && rest[2] == "heads":
		f.deleteRef(w, r, repo, strings.Join(rest[3:], "/"))
	default:
		return false
	}
	return true
}

// writer is the person whose token asks, when they may push to repo; it answers 401 for a token that is not a
// person's, 404 for a repository they cannot see, and 403 for one they only read.
func (f *Fake) writer(w http.ResponseWriter, r *http.Request, repo string) (User, bool) {
	if _, token, _ := strings.Cut(r.Header.Get("Authorization"), " "); strings.HasPrefix(token, "fake-app-token-") {
		return User{Login: AppLogin}, true
	}
	f.ensureIdentity()
	u, ok := f.bearer(w, r)
	if !ok {
		return u, false
	}
	same := func(name string) bool { return strings.EqualFold(name, repo) }
	switch {
	case slices.ContainsFunc(u.Repositories, same):
		return u, true
	case slices.ContainsFunc(u.ReadOnly, same):
		reply(w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
	default:
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	}
	return u, false
}

func (f *Fake) putFile(w http.ResponseWriter, r *http.Request, repo, path string) {
	u, ok := f.writer(w, r, repo)
	if !ok {
		return
	}
	var in struct {
		Message, Content, SHA, Branch string
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	text, err := base64.StdEncoding.DecodeString(in.Content)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	if in.Branch == "" {
		in.Branch = f.defaultBranch(repo)
	}
	h := f.branchHead(repo, in.Branch, false)
	old, had := "", false
	if h != nil {
		old, had = h.files[path]
	}
	switch {
	case h == nil:
		reply(w, http.StatusNotFound, map[string]string{"message": "Branch " + in.Branch + " not found"})
	case f.protected[strings.ToLower(repo)+"@"+in.Branch]:
		reply(w, http.StatusConflict, map[string]string{"message": "Repository rule violations found\n\nChanges must be made through a pull request."})
	case had && in.SHA == "":
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Invalid request.\n\n\"sha\" wasn't supplied."})
	case had && in.SHA != BlobOf(old), !had && in.SHA != "":
		reply(w, http.StatusConflict, map[string]string{"message": path + " does not match " + in.SHA})
	default:
		f.commitFile(w, h, Written{Repo: repo, Branch: in.Branch, Path: path, Text: string(text), Message: in.Message, By: u.Login, Gone: r.Method == http.MethodDelete})
	}
}

// commitFile writes or deletes the file on the branch at h and answers as the contents API does.
func (f *Fake) commitFile(w http.ResponseWriter, h *head, c Written) {
	f.nextID++
	h.commit, h.files[c.Path] = fmt.Sprintf("c%d", f.nextID), c.Text
	if c.Gone {
		delete(h.files, c.Path)
	}
	f.written = append(f.written, c)
	reply(w, http.StatusOK, map[string]any{"content": map[string]any{"path": c.Path, "sha": BlobOf(c.Text)}, "commit": map[string]any{"sha": h.commit}})
}

func (f *Fake) createRef(w http.ResponseWriter, r *http.Request, repo string) {
	if _, ok := f.writer(w, r, repo); !ok {
		return
	}
	var in struct{ Ref, SHA string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	branch := strings.TrimPrefix(in.Ref, "refs/heads/")
	if f.branchHead(repo, branch, false) != nil {
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Reference already exists"})
		return
	}
	for _, from := range f.heads[strings.ToLower(repo)] {
		if from.commit == in.SHA {
			h := f.branchHead(repo, branch, true)
			h.commit = from.commit
			for p, text := range from.files {
				h.files[p] = text
			}
			reply(w, http.StatusCreated, map[string]any{"ref": in.Ref, "object": map[string]any{"sha": in.SHA, "type": "commit"}})
			return
		}
	}
	reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Object does not exist"})
}

// merge puts head's files on base, as a merge does of a branch started from base's head when base has not moved.
func (f *Fake) merge(w http.ResponseWriter, r *http.Request, repo string) {
	if _, ok := f.writer(w, r, repo); !ok {
		return
	}
	var in struct{ Base, Head string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	base, head := f.branchHead(repo, in.Base, false), f.branchHead(repo, in.Head, false)
	switch {
	case base == nil || head == nil:
		reply(w, http.StatusNotFound, map[string]string{"message": "Base or head does not exist"})
	case f.protected[strings.ToLower(repo)+"@"+in.Base]:
		reply(w, http.StatusConflict, map[string]string{"message": "Repository rule violations found\n\nChanges must be made through a pull request."})
	default:
		f.nextID++
		base.commit, base.files = fmt.Sprintf("c%d", f.nextID), maps.Clone(head.files)
		reply(w, http.StatusCreated, map[string]any{"sha": base.commit})
	}
}

func (f *Fake) deleteRef(w http.ResponseWriter, r *http.Request, repo, branch string) {
	if _, ok := f.writer(w, r, repo); !ok {
		return
	}
	if f.branchHead(repo, branch, false) == nil {
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Reference does not exist"})
		return
	}
	delete(f.heads[strings.ToLower(repo)], branch)
	w.WriteHeader(http.StatusNoContent)
}

func (f *Fake) openPull(w http.ResponseWriter, r *http.Request, repo string) {
	u, ok := f.writer(w, r, repo)
	if !ok {
		return
	}
	var in struct{ Title, Head, Base, Body string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	h := f.branchHead(repo, in.Head, false)
	if h == nil || f.branchHead(repo, in.Base, false) == nil || in.Head == in.Base {
		reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Validation Failed"})
		return
	}
	f.nextID++
	pr := PullRequest{Repo: repo, Number: int(f.nextID), Title: in.Title, Body: in.Body, Author: u.Login, SHA: h.commit, Branch: in.Head}
	f.prs[key(repo, pr.Number)] = pr
	f.opened = append(f.opened, pr)
	reply(w, http.StatusCreated, map[string]any{"number": pr.Number, "html_url": fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)})
}

// SetIssue gives issue n of repo a state, open or closed.
func (f *Fake) SetIssue(repo string, n int, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.issues == nil {
		f.issues = map[string]string{}
	}
	f.issues[key(repo, n)] = state
}

// newestIssue answers the newest-first list of the repository's issues and pull requests with its newest pull request
// alone, as a shadow forge asks to number its own after it.
func (f *Fake) newestIssue(w http.ResponseWriter, repo string) {
	newest := []map[string]any{}
	for _, pr := range f.prs {
		if strings.EqualFold(pr.Repo, repo) && (len(newest) == 0 || pr.Number > newest[0]["number"].(int)) {
			newest = []map[string]any{{"number": pr.Number}}
		}
	}
	reply(w, http.StatusOK, newest)
}

// issueRead answers GET /repos/{repo}/issues, and GET /repos/{repo}/issues/{n} when rest holds n.
func (f *Fake) issueRead(w http.ResponseWriter, repo string, rest []string) {
	if len(rest) == 0 {
		f.newestIssue(w, repo)
		return
	}
	n, _ := strconv.Atoi(rest[0])
	f.issueState(w, repo, n)
}

func (f *Fake) issueState(w http.ResponseWriter, repo string, n int) {
	state, ok := f.issues[key(repo, n)]
	if !ok {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	reply(w, http.StatusOK, map[string]any{"number": n, "state": state})
}
