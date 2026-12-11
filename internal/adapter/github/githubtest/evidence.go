package githubtest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
	"github.com/go-git/go-git/v5/storage/memory"
)

// EvidenceCommit is what a ref under refs/moor/ points at: a commit, its parents and its files, path to content.
type EvidenceCommit struct {
	SHA     string
	Parents []string
	Files   map[string]string
}

// gitData is what the App pushed, by repository, and every ref it asked to make or move.
type gitData struct {
	repos map[string]*memory.Storage
	asked []string
	deny  bool
}

// DenyContents makes every push answer 403, as GitHub does for an App without contents: write.
func (f *Fake) DenyContents(deny bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.git.deny = deny
}

// RefWrites lists every ref the App asked to make or move, oldest first, wherever it sits.
func (f *Fake) RefWrites() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.git.asked)
}

// Evidence lists the refs under refs/moor/ of repo, each with the commit it points at.
func (f *Fake) Evidence(repo string) map[string]EvidenceCommit {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]EvidenceCommit{}
	st := f.git.repo(repo)
	for name, ref := range st.ReferenceStorage {
		if c, err := object.GetCommit(st, ref.Hash()); err == nil {
			out[name.String()] = evidenceCommit(c)
		}
	}
	return out
}

func evidenceCommit(c *object.Commit) EvidenceCommit {
	out := EvidenceCommit{SHA: c.Hash.String(), Files: map[string]string{}}
	for _, p := range c.ParentHashes {
		out.Parents = append(out.Parents, p.String())
	}
	files, err := c.Files()
	if err != nil {
		return out
	}
	_ = files.ForEach(func(file *object.File) error {
		text, err := file.Contents()
		out.Files[file.Name] = text
		return err //nolint:wrapcheck // a file that cannot be read shows as missing text in the test
	})
	return out
}

func (g *gitData) repo(name string) *memory.Storage {
	name = strings.ToLower(name)
	if g.repos[name] == nil {
		g.repos[name] = memory.NewStorage()
	}
	return g.repos[name]
}

// noteRefWrite notes the ref a call of the git data API asks the App to make or move, so a test sees what it touched.
func (f *Fake) noteRefWrite(r *http.Request, rest []string) {
	_, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.HasPrefix(token, "fake-app-token-") || len(rest) < 2 || rest[0] != "git" || rest[1] != "refs" || (r.Method != http.MethodPost && r.Method != http.MethodPatch) {
		return
	}
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	in := struct{ Ref string }{"refs/" + strings.Join(rest[2:], "/")}
	_ = json.Unmarshal(body, &in)
	f.git.asked = append(f.git.asked, in.Ref)
}

// pushRoute serves git push over HTTP to the App's token, which may write only under refs/moor/.
func (f *Fake) pushRoute(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 || !strings.HasSuffix(parts[1], ".git") {
		return false
	}
	asks := r.URL.Query().Get("service") == transport.ReceivePackServiceName && strings.Join(parts[2:], "/") == "info/refs"
	if !asks && parts[2] != transport.ReceivePackServiceName {
		return false
	}
	_, token, _ := r.BasicAuth()
	switch {
	case f.git.deny || !strings.HasPrefix(token, "fake-app-token-"):
		http.Error(w, "Write access to repository not granted.", http.StatusForbidden)
	case !f.broken(w):
		f.servePush(w, r, parts, asks)
	}
	return true
}

func (f *Fake) servePush(w http.ResponseWriter, r *http.Request, parts []string, asks bool) {
	st := f.git.repo(parts[0] + "/" + strings.TrimSuffix(parts[1], ".git"))
	ep := &transport.Endpoint{Path: "repo"}
	s, err := server.NewServer(server.MapLoader{ep.String(): st}).NewReceivePackSession(ep, nil)
	if err == nil && asks {
		err = advertise(w, r, s)
	} else if err == nil {
		err = f.takePush(w, r, s)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func advertise(w http.ResponseWriter, r *http.Request, s transport.ReceivePackSession) error {
	refs, err := s.AdvertisedReferencesContext(r.Context())
	if err != nil {
		return err //nolint:wrapcheck // the fake answers with it as it is
	}
	refs.Prefix = [][]byte{[]byte("# service=" + transport.ReceivePackServiceName), pktline.Flush}
	w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
	return refs.Encode(w) //nolint:wrapcheck // the fake answers with it as it is
}

func (f *Fake) takePush(w http.ResponseWriter, r *http.Request, s transport.ReceivePackSession) error {
	req := packp.NewReferenceUpdateRequest()
	if err := req.Decode(r.Body); err != nil {
		return err //nolint:wrapcheck // the fake answers with it as it is
	}
	for _, c := range req.Commands {
		f.git.asked = append(f.git.asked, c.Name.String())
		if !strings.HasPrefix(c.Name.String(), "refs/moor/") || c.New == plumbing.ZeroHash {
			http.Error(w, "the fake lets the App write refs under refs/moor/ only, not "+c.Name.String(), http.StatusForbidden)
			return nil
		}
	}
	report, err := s.ReceivePack(r.Context(), req)
	if report == nil {
		return err //nolint:wrapcheck // the fake answers with it as it is
	}
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	return report.Encode(w) //nolint:wrapcheck // the fake answers with it as it is
}
