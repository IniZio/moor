package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/IniZio/moor/internal/domain"
)

// maxGrantedPack caps the pack of a push to a default branch, which the proxy holds to read before it goes on.
const maxGrantedPack = 64 << 20

// fetchTimeout bounds the fetch of the default branch's head that a granted push is compared with.
const fetchTimeout = 2 * time.Minute

// grantedDefault is the task spec's push_default grant on the repository at path, false when there is none.
func grantedDefault(pol *domain.Policy, path string) (domain.DefaultPush, bool) {
	name := pushed("POST", path)
	repo := pol.Repo
	if t, ok := pol.Pushable(name); ok {
		repo = t.Repo
	} else if !strings.EqualFold(name, string(pol.Repo.Path)) {
		return domain.DefaultPush{}, false
	}
	return pol.DefaultPushOf(repo)
}

// pushedURL is the address of the pushed repository, without /git-receive-pack.
func pushedURL(r *http.Request) string {
	u := *r.URL
	u.User, u.RawQuery = nil, ""
	u.Path, u.RawPath = strings.TrimSuffix(u.Path, receivePack), ""
	return u.String()
}

// judgeDefault reads the pack of a push that updates the default branch with c, and judges c by checkDefault. It gives
// the pack for the push to go on with.
func (p *Proxy) judgeDefault(r *http.Request, authorize func(*http.Request) error, grant domain.DefaultPush, c *packp.Command, body io.Reader) (io.Reader, refused, bool) {
	pack, err := io.ReadAll(io.LimitReader(body, maxGrantedPack+1))
	if err == nil && len(pack) > maxGrantedPack {
		err = errors.New("its pack is larger than 64 MiB")
	}
	if err != nil {
		return bytes.NewReader(pack), refused{domain.DenyPush, uncheckable(grant, err)}, true
	}
	f, no := p.checkDefault(r, pushedURL(r), authorize, grant, c, pack)
	return bytes.NewReader(pack), f, no
}

// checkDefault judges c, an update of the default branch that grant may allow: the forge's head must be c's old
// commit, c's new commit must descend from it, and every path changed between the two must match a glob of the grant.
// It reads the old commit's trees from the forge with the rule's credential, as authorize sets it, and the new ones
// from pack, the push's own.
func (p *Proxy) checkDefault(r *http.Request, repoURL string, authorize func(*http.Request) error, grant domain.DefaultPush, c *packp.Command, pack []byte) (refused, bool) {
	oldC, newC, err := p.commits(r, repoURL, authorize, c, pack)
	if err != nil {
		return refused{domain.DenyPush, uncheckable(grant, err)}, true
	}
	if ff, err := oldC.IsAncestor(newC); err != nil || !ff {
		return refused{domain.DenyPush, fmt.Sprintf("pushing to the default branch is allowed by the push_default grant of the task spec on %s only as a fast-forward of %s", grant.Repo.Path, c.Old)}, true
	}
	changes, err := diffTrees(oldC, newC)
	if err != nil {
		return refused{domain.DenyPush, uncheckable(grant, err)}, true
	}
	if name, off := offPaths(changes, grant.Paths); off {
		return refused{domain.DenyPush, fmt.Sprintf("pushing to the default branch changes %s, which no path of the push_default grant of the task spec on %s matches: %s", shown(name), grant.Repo.Path, strings.Join(grant.Paths, ", "))}, true
	}
	return refused{}, false
}

// commits are c's old commit, fetched from the forge, and its new one, read from pack, which may lean on the old.
func (p *Proxy) commits(r *http.Request, repoURL string, authorize func(*http.Request) error, c *packp.Command, pack []byte) (*object.Commit, *object.Commit, error) {
	st := memory.NewStorage()
	if err := p.fetchCommit(r, repoURL, authorize, c.Old, st); err != nil {
		return nil, nil, err
	}
	if len(pack) > 0 {
		if err := packfile.UpdateObjectStorage(st, bytes.NewReader(pack)); err != nil {
			return nil, nil, fmt.Errorf("read the pushed pack: %w", err)
		}
	}
	oldC, err := object.GetCommit(st, c.Old)
	if err != nil {
		return nil, nil, fmt.Errorf("read the head of the default branch: %w", err)
	}
	newC, err := object.GetCommit(st, c.New)
	if err != nil {
		return nil, nil, fmt.Errorf("the pushed commit is not in the push: %w", err)
	}
	return oldC, newC, nil
}

// offPaths is the first path a change touches, on either side of a rename, that no glob matches.
func offPaths(changes object.Changes, globs []string) (string, bool) {
	for _, ch := range changes {
		for _, name := range []string{ch.From.Name, ch.To.Name} {
			if name != "" && !matchesAny(globs, name) {
				return name, true
			}
		}
	}
	return "", false
}

// fetchCommit fetches commit, with its trees and files but none of its history, from the repository at repoURL into st.
func (p *Proxy) fetchCommit(r *http.Request, repoURL string, authorize func(*http.Request) error, commit plumbing.Hash, st *memory.Storage) error {
	ep, err := transport.NewEndpoint(repoURL)
	if err != nil {
		return fmt.Errorf("read the repository address: %w", err)
	}
	client := githttp.NewClient(&http.Client{Timeout: fetchTimeout, Transport: authorized{base: p.gp.Tr, set: authorize}})
	s, err := client.NewUploadPackSession(ep, nil)
	if err != nil {
		return fmt.Errorf("open a fetch: %w", err)
	}
	defer func() { _ = s.Close() }()
	adv, err := s.AdvertisedReferencesContext(r.Context())
	if err != nil {
		return fmt.Errorf("list the refs: %w", err)
	}
	req := packp.NewUploadPackRequestFromCapabilities(adv.Capabilities)
	req.Wants = []plumbing.Hash{commit}
	req.Depth = packp.DepthCommits(1)
	req.Capabilities.Delete(capability.Sideband64k)
	req.Capabilities.Delete(capability.Sideband)
	if err := req.Capabilities.Set(capability.Shallow); err != nil {
		return fmt.Errorf("ask a shallow fetch: %w", err)
	}
	resp, err := s.UploadPack(r.Context(), req)
	if err != nil {
		return fmt.Errorf("fetch %s, the head the push names: %w", commit, err)
	}
	defer func() { _ = resp.Close() }()
	if err := packfile.UpdateObjectStorage(st, resp); err != nil {
		return fmt.Errorf("read the fetched pack: %w", err)
	}
	return nil
}

// authorizer sets on a request of the proxy's own the credential inject would set for the rule and bound.
func (p *Proxy) authorizer(pol *domain.Policy, rule domain.Rule, bound string) func(*http.Request) error {
	return func(up *http.Request) error {
		if _, resp := p.inject(up, pol, rule, bound); resp != nil {
			_ = resp.Body.Close()
			return errors.New("the proxy could not read credential " + strconv.Quote(rule.Credential))
		}
		return nil
	}
}

// authorized sends each request of the fetch with the credential set calls for.
type authorized struct {
	base http.RoundTripper
	set  func(*http.Request) error
}

func (a authorized) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if err := a.set(r); err != nil {
		return nil, err
	}
	return a.base.RoundTrip(r) //nolint:wrapcheck // the fetch names its step
}

func diffTrees(oldC, newC *object.Commit) (object.Changes, error) {
	oldT, err := oldC.Tree()
	if err != nil {
		return nil, fmt.Errorf("read the tree of the default branch: %w", err)
	}
	newT, err := newC.Tree()
	if err != nil {
		return nil, fmt.Errorf("read the pushed tree: %w", err)
	}
	changes, err := object.DiffTree(oldT, newT)
	if err != nil {
		return nil, fmt.Errorf("compare the trees: %w", err)
	}
	return changes, nil
}

// matchesAny is true when a glob matches path. Paths compare with case, as git keeps them.
func matchesAny(globs []string, path string) bool {
	for _, g := range globs {
		if ok, err := doublestar.Match(g, path); err == nil && ok {
			return true
		}
	}
	return false
}

// uncheckable is the refusal of a push to the default branch the proxy could not judge against grant.
func uncheckable(grant domain.DefaultPush, err error) string {
	return fmt.Sprintf("pushing to the default branch could not be checked against the push_default grant of the task spec on %s: %s", grant.Repo.Path, shown(err.Error()))
}

// otherwise gives n statuses: detail for command i, and the others refused with it.
func otherwise(n, i int, detail string) []string {
	out := make([]string, n)
	for j := range out {
		out[j] = pushOther
	}
	out[i] = detail
	return out
}
