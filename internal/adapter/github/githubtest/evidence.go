package githubtest

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // git names objects by SHA-1; the fake names them the same way
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// EvidenceCommit is what a ref under refs/moor/ points at: a commit, its parents and its files, path to content.
type EvidenceCommit struct {
	SHA     string
	Parents []string
	Files   map[string]string
}

// gitData is what the App wrote through the git data API: blobs, trees and commits by sha, and refs under refs/moor/
// by repository and name.
type gitData struct {
	blobs   map[string]string
	trees   map[string]map[string]string
	commits map[string]EvidenceCommit
	refs    map[string]map[string]string
	asked   []string
	deny    bool
}

// DenyContents makes every git data write answer 403, as GitHub does for an App without contents: write.
func (f *Fake) DenyContents(deny bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gitData().deny = deny
}

// RefWrites lists every ref the App asked to make or move, oldest first, wherever it sits.
func (f *Fake) RefWrites() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.gitData().asked)
}

// Evidence lists the refs under refs/moor/ of repo, each with the commit it points at.
func (f *Fake) Evidence(repo string) map[string]EvidenceCommit {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.gitData()
	out := map[string]EvidenceCommit{}
	for ref, sha := range g.refs[strings.ToLower(repo)] {
		out[ref] = g.commits[sha]
	}
	return out
}

func (f *Fake) gitData() *gitData {
	if f.git == nil {
		f.git = &gitData{blobs: map[string]string{}, trees: map[string]map[string]string{}, commits: map[string]EvidenceCommit{}, refs: map[string]map[string]string{}}
	}
	return f.git
}

func gitName(kind string, v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha1.Sum(append([]byte(kind+"\x00"), b...))) //nolint:gosec // a fake object name
}

// gitDataRoute serves the App's git data writes: blobs, trees, commits, and refs under refs/moor/. It notes every ref
// the App asks to make or move, so a test sees what the adapter touched; a new branch goes on to the branch routes, and
// a move of any ref outside refs/moor/ is refused.
func (f *Fake) gitDataRoute(w http.ResponseWriter, r *http.Request, repo string, rest []string) bool {
	_, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.HasPrefix(token, "fake-app-token-") || len(rest) < 2 || rest[0] != "git" || !gitWrite(r.Method, rest) {
		return false
	}
	g := f.gitData()
	body, _ := io.ReadAll(r.Body)
	var in gitWriteBody
	if err := json.Unmarshal(body, &in); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return true
	}
	if rest[1] == "refs" {
		if len(rest) > 2 {
			in.Ref = "refs/" + strings.Join(rest[2:], "/")
		}
		g.asked = append(g.asked, in.Ref)
		if len(rest) == 2 && !strings.HasPrefix(in.Ref, "refs/moor/") {
			r.Body = io.NopCloser(bytes.NewReader(body))
			return false
		}
	}
	if g.deny {
		reply(w, http.StatusForbidden, map[string]string{"message": "Resource not accessible by integration"})
		return true
	}
	status, out := g.write(strings.ToLower(repo), rest[1:], in)
	reply(w, status, out)
	return true
}

func gitWrite(method string, rest []string) bool {
	switch rest[1] {
	case "blobs", "trees", "commits":
		return method == http.MethodPost && len(rest) == 2
	case "refs":
		return (method == http.MethodPost && len(rest) == 2) || method == http.MethodPatch
	}
	return false
}

type gitWriteBody struct {
	Content, Encoding string
	BaseTree          string `json:"base_tree"`
	Tree              json.RawMessage
	Message           string
	Parents           []string
	Ref, SHA          string
	Force             bool
}

type treeEntry struct{ Path, Mode, Type, SHA string }

func (g *gitData) write(repo string, rest []string, in gitWriteBody) (int, any) {
	switch rest[0] {
	case "blobs":
		return g.blob(in)
	case "trees":
		return g.tree(in)
	case "commits":
		return g.commit(repo, in)
	}
	return g.ref(repo, in.Ref, in.SHA, len(rest) > 1)
}

func (g *gitData) blob(in gitWriteBody) (int, any) {
	body, err := base64.StdEncoding.DecodeString(in.Content)
	if in.Encoding != "base64" || err != nil {
		return http.StatusUnprocessableEntity, map[string]string{"message": "the fake takes base64 blobs only"}
	}
	sha := BlobOf(string(body))
	g.blobs[sha] = string(body)
	return http.StatusCreated, map[string]string{"sha": sha}
}

func (g *gitData) tree(in gitWriteBody) (int, any) {
	var entries []treeEntry
	if err := json.Unmarshal(in.Tree, &entries); err != nil || in.BaseTree != "" {
		return http.StatusUnprocessableEntity, map[string]string{"message": "the fake takes a whole tree of blobs"}
	}
	files := map[string]string{}
	for _, e := range entries {
		if _, ok := g.blobs[e.SHA]; !ok || e.Type != "blob" || e.Mode != "100644" {
			return http.StatusUnprocessableEntity, map[string]string{"message": "tree.sha " + e.SHA + " is not a valid blob"}
		}
		files[e.Path] = e.SHA
	}
	sha := gitName("tree", files)
	g.trees[sha] = files
	return http.StatusCreated, map[string]string{"sha": sha}
}

func (g *gitData) commit(repo string, in gitWriteBody) (int, any) {
	var tree string
	files, ok := g.trees[strings.Trim(string(in.Tree), "\"")]
	if ok {
		tree = strings.Trim(string(in.Tree), "\"")
	}
	if !ok {
		return http.StatusUnprocessableEntity, map[string]string{"message": "Tree SHA does not exist"}
	}
	c := EvidenceCommit{Parents: in.Parents, Files: map[string]string{}}
	for p, blob := range files {
		c.Files[p] = g.blobs[blob]
	}
	c.SHA = gitName("commit", []any{tree, in.Parents, in.Message})
	g.commits[c.SHA] = c
	return http.StatusCreated, map[string]any{"sha": c.SHA, "html_url": "https://github.com/" + repo + "/commit/" + c.SHA, "tree": map[string]string{"sha": tree}}
}

// ref makes a ref, or moves one with update. The App may write only under refs/moor/.
func (g *gitData) ref(repo, ref, sha string, update bool) (int, any) {
	if !strings.HasPrefix(ref, "refs/moor/") || slices.Contains(strings.Split(ref, "/"), "..") {
		return http.StatusForbidden, map[string]string{"message": "the fake lets the App write refs under refs/moor/ only, not " + ref}
	}
	if _, ok := g.commits[sha]; !ok {
		return http.StatusUnprocessableEntity, map[string]string{"message": "Object does not exist"}
	}
	if g.refs[repo] == nil {
		g.refs[repo] = map[string]string{}
	}
	_, exists := g.refs[repo][ref]
	switch {
	case update && !exists:
		return http.StatusUnprocessableEntity, map[string]string{"message": "Reference does not exist"}
	case !update && exists:
		return http.StatusUnprocessableEntity, map[string]string{"message": "Reference already exists"}
	}
	g.refs[repo][ref] = sha
	return map[bool]int{true: http.StatusOK, false: http.StatusCreated}[update], map[string]any{"ref": ref, "object": map[string]string{"sha": sha, "type": "commit"}}
}
