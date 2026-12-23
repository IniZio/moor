package proxy

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elazarl/goproxy"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// githubWeb is the host git reaches GitHub's repositories on.
const githubWeb = "github.com"

// gitServices are the ends of the smart HTTP paths of a repository, after its owner/name and an optional .git.
var gitServices = []string{"/info/refs", "/git-upload-pack", "/git-receive-pack"}

// Shadow is the shadow forge of the task a Try measures: it answers the task's calls to GitHub at
// /{host}/{GitHub's own path}. It keeps its copy equal to the stored one, so it needs nothing of the proxy to save.
type Shadow interface {
	http.Handler
}

// OpenShadow opens the copy of c's repository, starting where c says, reading GitHub with token, over store, the arm's
// stored copy of the repository, which the copy loads and saves to. It gives the bytes the copy holds on disk.
type OpenShadow func(ctx context.Context, c domain.Copy, token func(context.Context) (string, error), store CopyStore) (Shadow, int64, error)

// shadowState holds the copies of the proxy's task, one for each repository of its policy's list, each served on a
// loopback port once open. Each copy opens under its own lock, so a slow open holds no request for another.
type shadowState struct {
	mu     sync.Mutex
	open   map[string]*openCopy
	srvs   []*http.Server
	closed bool
	// limit is the longest an open may take, shadowLimit when zero.
	limit time.Duration
}

// openCopy is one repository's copy: its address once open, empty until then and after an open that failed.
type openCopy struct {
	mu   sync.Mutex
	base string
}

// measured is true for the policy of a task a Try measures.
func measured(pol *domain.Policy) bool { return pol.ReadOnly || len(pol.Copies) > 0 }

// copyFor is the copy of the list that a request of a measured task goes to: git over HTTP of a repository of the list on
// GitHub, GitHub's API at or under /repos/{owner}/{name} of one, and GraphQL to the task's own repository's copy.
// Repositories compare by whole path segments, without regard to case.
func copyFor(pol *domain.Policy, host, path string) (domain.Copy, bool) {
	segs := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case host == githubAPI && strings.TrimSuffix(path, "/") == graphQLPath:
		return listedCopy(pol, pol.Repo)
	case host == githubAPI && len(segs) >= 3 && segs[0] == "repos":
		return listedCopy(pol, githubRepo(segs[1], segs[2]))
	case host == githubWeb && len(segs) >= 3 && slices.Contains(gitServices, strings.ToLower("/"+strings.Join(segs[2:], "/"))):
		return listedCopy(pol, githubRepo(segs[0], strings.TrimSuffix(segs[1], ".git")))
	}
	return domain.Copy{}, false
}

func githubRepo(owner, name string) domain.Repo {
	return domain.Repo{Host: domain.DefaultRepoHost, Path: domain.RepoPath(owner + "/" + name)}
}

// listedCopy is the copy of repo in the policy's list, which only a repository on GitHub has.
func listedCopy(pol *domain.Policy, repo domain.Repo) (domain.Copy, bool) {
	for _, c := range pol.Copies {
		if c.Repo.Host == domain.DefaultRepoHost && sameRepo(c.Repo, repo) {
			return c, true
		}
	}
	return domain.Copy{}, false
}

func sameRepo(a, b domain.Repo) bool {
	return strings.EqualFold(string(a.Host), string(b.Host)) && strings.EqualFold(string(a.Path), string(b.Path))
}

// toCopy sends the request to c's copy in place of the forge, opening the copy at its first request. An answer that
// names a reason in X-Deny-Reason is reported as the proxy's own refusals are: a write the copy does not simulate,
// refused with shadow_unsimulated, with the Try's advice, and any other reason with the answer's own text.
func (p *Proxy) toCopy(c domain.Copy, host string, port int, path string, rule domain.Rule) goproxy.RoundTripper {
	return goproxy.RoundTripperFunc(func(r *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
		base, err := p.copyAt(r.Context(), c, rule)
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not open the Try's copy of "+string(c.Repo.Path)+": "+err.Error()+"\n"), nil
		}
		out, err := copyRequest(r, base, host)
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not address the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		resp, err := shadowTransport.RoundTrip(out)
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not reach the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		if reason := resp.Header.Get("X-Deny-Reason"); reason != "" {
			go p.report(host, port, domain.Method(r.Method), path, shadowVerdict(resp, reason, rule.Name))
		}
		return resp, nil
	})
}

// copyRequest is r sent to the copy served at base, under /{host}, with no credential.
func copyRequest(r *http.Request, base, host string) (*http.Request, error) {
	u, err := url.Parse(base + "/" + host + r.URL.EscapedPath())
	if err != nil {
		return nil, err //nolint:wrapcheck // the parse error names the address
	}
	u.RawQuery = r.URL.RawQuery
	out := r.Clone(r.Context())
	out.URL, out.Host, out.RequestURI = u, u.Host, ""
	out.Header.Del("Authorization")
	return out, nil
}

// copyTransport sends a request of the proxy's own to c's copy, as toCopy sends the task's, opening the copy when it
// is not open yet.
type copyTransport struct {
	p    *Proxy
	c    domain.Copy
	rule domain.Rule
}

func (t copyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	base, err := t.p.copyAt(r.Context(), t.c, t.rule)
	if err != nil {
		return nil, fmt.Errorf("open the Try's copy of %s: %w", t.c.Repo.Path, err)
	}
	host, _ := target(r)
	out, err := copyRequest(r, base, host)
	if err != nil {
		return nil, fmt.Errorf("address the Try's copy: %w", err)
	}
	resp, err := shadowTransport.RoundTrip(out)
	if err != nil {
		return nil, err //nolint:wrapcheck // the fetch names its step
	}
	resp.Request = r // the caller's request, so the fetch reads no redirect into the copy's address
	return resp, nil
}

// refuseUnsent refuses with refused a write of a task a Try measures whose credential the policy withholds, as GitHub's 401
// makes a real run's refusal, without sending it: no write of a measured task reaches GitHub.
func (p *Proxy) refuseUnsent(pol *domain.Policy, host string, port int, refused verdict) goproxy.RoundTripper {
	return goproxy.RoundTripperFunc(func(r *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
		return p.refuse(r, pol, host, port, refused), nil
	})
}

// shadowVerdict is the shadow's refusal named by reason: the Try's advice for a write it does not simulate, and the
// answer's own text for any other.
func shadowVerdict(resp *http.Response, reason, rule string) verdict {
	v := verdict{reason: domain.DenyReason(reason), rule: rule}
	if v.reason == domain.DenyShadow {
		v.advice = tryReadOnly
	} else {
		v.detail = peekText(resp, maxShadowDetail)
	}
	return v
}

// maxShadowDetail is the most of a shadow's answer that a report keeps as its detail.
const maxShadowDetail = 1 << 10

// peekText is the first n bytes of resp's body as text, which resp's body still gives whole.
func peekText(resp *http.Response, n int) string {
	head, _ := io.ReadAll(io.LimitReader(resp.Body, int64(n)))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
	return strings.TrimSpace(strings.ToValidUTF8(string(head), ""))
}

// shadowTransport reaches the shadow on loopback, never through a proxy.
var shadowTransport = &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Minute}

var errNoShadow = errors.New("this proxy has no shadow forge")

// shadowLimit is the longest a seed of a Try's shadow may take: a blobless copy of a large repository takes about a minute.
const shadowLimit = 5 * time.Minute

// copyAt is the address of c's copy, opened with the read token of rule on the first call, over the stored copy the
// portal keeps. An open that fails is tried again at the next call.
func (p *Proxy) copyAt(ctx context.Context, c domain.Copy, rule domain.Rule) (string, error) {
	s := &p.shadow
	key := strings.ToLower(string(c.Repo.Host) + "/" + string(c.Repo.Path))
	s.mu.Lock()
	if s.open == nil {
		s.open = map[string]*openCopy{}
	}
	o := s.open[key]
	if o == nil {
		o = &openCopy{}
		s.open[key] = o
	}
	s.mu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.base != "" {
		return o.base, nil
	}
	if p.cfg.Shadow == nil {
		return "", errNoShadow
	}
	sh, err := p.seedShadow(ctx, c, p.readToken(rule, c.Repo))
	if err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err //nolint:wrapcheck // the listen error names the address
	}
	srv := &http.Server{Handler: sh, ReadHeaderTimeout: 30 * time.Second}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return "", errStopped
	}
	s.srvs = append(s.srvs, srv)
	s.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	o.base = "http://" + ln.Addr().String()
	return o.base, nil
}

var errStopped = errors.New("the proxy is stopping")

// seedShadow opens c's copy within the proxy's limit, logs how long it took, and reports it to the portal.
func (p *Proxy) seedShadow(ctx context.Context, c domain.Copy, token func(context.Context) (string, error)) (Shadow, error) {
	limit := cmp.Or(p.shadow.limit, shadowLimit)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	sh, size, err := p.cfg.Shadow(ctx, c, token, p.copies(c.Repo))
	took := time.Since(start)
	p.cfg.Log.Info("shadow seeded", "repo", c.Repo.Path, "took", took.Round(time.Millisecond), "bytes", size, "err", err)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("copying %s from GitHub took longer than %s, so the Try's task cannot read its repository", c.Repo.Path, limit)
	}
	if err == nil {
		go p.reportOpened(c.Repo, took, size)
	}
	return sh, err
}

// reportOpened tells the portal the copy of repo opened, for the note on the task's page. It runs beside the request,
// which never waits for it, and a failed call is only logged.
func (p *Proxy) reportOpened(repo domain.Repo, took time.Duration, size int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	in := wire.CopyOpened{TookMS: took.Milliseconds(), Bytes: size}
	if err := p.call(ctx, http.MethodPost, p.copyPath(repo)+"/opened", in, nil); err != nil {
		p.cfg.Log.Warn("report opened copy", "repo", repo.Path, "err", err)
	}
}

// readToken is the value rule's credential adds for repo under the newest policy, which for a task a Try measures is a
// read token. None when the policy gives none or withholds it there.
func (p *Proxy) readToken(rule domain.Rule, repo domain.Repo) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		pol := p.policy.Load()
		if pol == nil || !pol.Gives(rule.Credential) || pol.Ungranted.Withholds(rule.Credential, repo) {
			return "", nil
		}
		bound := string(repo.Path)
		if sameRepo(repo, pol.Repo) {
			bound = ""
		}
		return p.value(ctx, pol, valueKey{rule.Credential, bound})
	}
}

// closeShadow stops serving every copy, and any copy that opens after.
func (p *Proxy) closeShadow() {
	p.shadow.mu.Lock()
	defer p.shadow.mu.Unlock()
	p.shadow.closed = true
	for _, srv := range p.shadow.srvs {
		_ = srv.Close()
	}
}
