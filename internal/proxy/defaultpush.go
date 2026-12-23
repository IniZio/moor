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

// grantedDefault is the task spec's push_default grant and push rules on the repository at path, false when there is none.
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

// scope is what a push to one branch may change under a grant, and how its refusals say so.
type scope struct {
	grant domain.DefaultPush
	// branch is the pushed branch, and old is set when the grant's push_default paths cover it as the default branch.
	branch string
	old    bool
	paths  []string
	any    bool
}

// scopeOf is what a push command on a branch may change, and whether a rule of grant names the branch at all. A branch
// the grant's rules name is judged by them, the default branch or not: only its name decides.
func scopeOf(c *packp.Command, defaultBranch string, grant domain.DefaultPush, granted bool) (scope, bool) {
	if !granted || !c.Name.IsBranch() {
		return scope{}, false
	}
	isDefault := toDefault(c, defaultBranch)
	paths, anyPath, ok := grant.PathsFor(c.Name.Short(), isDefault)
	return scope{grant: grant, branch: c.Name.Short(), old: isDefault && len(grant.Paths) > 0, paths: paths, any: anyPath}, ok
}

func (s scope) what() string {
	if s.old {
		return "pushing to the default branch"
	}
	return "pushing to " + shown(s.branch)
}

func (s scope) by() string {
	if s.old {
		return "this task's permissions.push_default on " + string(s.grant.Repo.Path)
	}
	return "this task's push rule on " + string(s.grant.Repo.Path)
}

// ruled is a command of a push that goes on to checkRuled, with where it stands in the push.
type ruled struct {
	at int
	c  *packp.Command
	s  scope
}

func ruledCommands(cmds []*packp.Command, defaultBranch string, grant domain.DefaultPush, granted bool) []ruled {
	var out []ruled
	for i, c := range cmds {
		if s, ok := scopeOf(c, defaultBranch, grant, granted); ok && c.Action() == packp.Update {
			out = append(out, ruled{i, c, s})
		}
	}
	return out
}

// judgeRuled reads the pack of a push that updates branches a rule names, and judges each by checkRuled. It gives the
// pack for the push to go on with, and the place in the push of the command it refused.
func (p *Proxy) judgeRuled(r *http.Request, from http.RoundTripper, grant domain.DefaultPush, cmds []ruled, body io.Reader) (io.Reader, refused, int, bool) {
	pack, err := io.ReadAll(io.LimitReader(body, maxGrantedPack+1))
	if err == nil && len(pack) > maxGrantedPack {
		err = errors.New("its pack is larger than 64 MiB")
	}
	if err != nil {
		return bytes.NewReader(pack), refused{domain.DenyPush, uncheckable(cmds[0].s, err)}, cmds[0].at, true
	}
	for _, u := range cmds {
		if f, no := p.checkRuled(r, pushedURL(r), from, u.s, u.c, pack); no {
			return bytes.NewReader(pack), f, u.at, true
		}
	}
	return bytes.NewReader(pack), refused{}, 0, false
}

// checkRuled judges c, an update of a branch that a rule may allow: the forge's head must be c's old commit, c's new
// commit must descend from it, and every path changed between the two must match a glob of the rule, when it has any.
// It reads the old commit's trees through from, which reaches the repository the push goes to, and the new ones from
// pack, the push's own.
func (p *Proxy) checkRuled(r *http.Request, repoURL string, from http.RoundTripper, s scope, c *packp.Command, pack []byte) (refused, bool) {
	oldC, newC, err := p.commits(r, repoURL, from, c, pack)
	if err != nil {
		return refused{domain.DenyPush, uncheckable(s, err)}, true
	}
	if ff, err := oldC.IsAncestor(newC); err != nil || !ff {
		return refused{domain.DenyPush, fmt.Sprintf("%s is allowed by %s only as a fast-forward of %s", s.what(), s.by(), c.Old)}, true
	}
	if s.any {
		return refused{}, false
	}
	changes, err := diffTrees(oldC, newC)
	if err != nil {
		return refused{domain.DenyPush, uncheckable(s, err)}, true
	}
	if name, off := offPaths(changes, s.paths); off {
		return refused{domain.DenyPush, fmt.Sprintf("%s changes %s, which no path of %s matches: %s", s.what(), shown(name), s.by(), strings.Join(s.paths, ", "))}, true
	}
	return refused{}, false
}

// commits are c's old commit, fetched through from, and its new one, read from pack, which may lean on the old.
func (p *Proxy) commits(r *http.Request, repoURL string, from http.RoundTripper, c *packp.Command, pack []byte) (*object.Commit, *object.Commit, error) {
	st := memory.NewStorage()
	if err := fetchCommit(r, repoURL, from, c.Old, st); err != nil {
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

// fetchCommit fetches commit, with its trees and files but none of its history, from the repository at repoURL, through
// from, into st.
func fetchCommit(r *http.Request, repoURL string, from http.RoundTripper, commit plumbing.Hash, st *memory.Storage) error {
	ep, err := transport.NewEndpoint(repoURL)
	if err != nil {
		return fmt.Errorf("read the repository address: %w", err)
	}
	client := githttp.NewClient(&http.Client{Timeout: fetchTimeout, Transport: from})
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

// oldCommitFrom reaches the repository a ruled push goes to, for its old commit: the copy that a push of a task a Try
// measures goes to, with no credential, and the forge, with the credential inject would set, for any other push.
func (p *Proxy) oldCommitFrom(pol *domain.Policy, v verdict) http.RoundTripper {
	if v.copy != nil {
		return copyTransport{p: p, c: *v.copy, rule: *v.pass}
	}
	return authorized{base: p.gp.Tr, set: p.authorizer(pol, *v.pass, v.bound)}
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

// uncheckable is the refusal of a push the proxy could not judge against the grant of s.
func uncheckable(s scope, err error) string {
	return fmt.Sprintf("%s could not be checked against %s: %s", s.what(), s.by(), shown(err.Error()))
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
