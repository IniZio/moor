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

// OpenShadow opens the shadow of repo, owner/name, reading GitHub with token, over store, the arm's stored copy of the
// repository, which the shadow loads and saves to.
type OpenShadow func(ctx context.Context, repo string, token func(context.Context) (string, error), store CopyStore) (Shadow, error)

// shadowState is the one shadow forge of the proxy's task, served on a loopback port once seeded.
type shadowState struct {
	mu   sync.Mutex
	srv  *http.Server
	base string
	// limit is the longest a seed may take, shadowLimit when zero.
	limit time.Duration
}

// shadowed is true for a request of a task a Try measures that its Try's shadow forge answers: git over HTTP of the
// task's own repository on GitHub, and GitHub's API about that repository or through GraphQL.
func shadowed(pol *domain.Policy, host, path string) bool {
	if !pol.ReadOnly || pol.Repo.Host != domain.DefaultRepoHost {
		return false
	}
	own, low := "/"+strings.ToLower(string(pol.Repo.Path)), strings.ToLower(path)
	switch host {
	case githubAPI:
		return strings.TrimSuffix(low, "/") == graphQLPath || low == "/repos"+own || strings.HasPrefix(low, "/repos"+own+"/")
	case githubWeb:
		rest, ok := strings.CutPrefix(low, own)
		return ok && slices.Contains(gitServices, strings.TrimPrefix(rest, ".git"))
	}
	return false
}

// toShadow sends the request to the task's shadow forge in place of the forge, opening the shadow at the first. An answer
// that names a reason in X-Deny-Reason is reported as the proxy's own refusals are: a write the shadow does not
// simulate, refused with shadow_unsimulated, with the Try's advice, and any other reason with the answer's own text.
func (p *Proxy) toShadow(host string, port int, path string, rule domain.Rule) goproxy.RoundTripper {
	return goproxy.RoundTripperFunc(func(r *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
		base, err := p.shadowAt(r.Context(), rule)
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not open the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		u, err := url.Parse(base + "/" + host + r.URL.EscapedPath())
		if err != nil {
			return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, "the proxy could not address the Try's shadow forge: "+err.Error()+"\n"), nil
		}
		u.RawQuery = r.URL.RawQuery
		out := r.Clone(r.Context())
		out.URL, out.Host, out.RequestURI = u, u.Host, ""
		out.Header.Del("Authorization")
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

// shadowAt is the address of the task's shadow, opened with the read token of rule on the first call, over the stored
// copy the portal keeps. An open that fails is tried again at the next call.
func (p *Proxy) shadowAt(ctx context.Context, rule domain.Rule) (string, error) {
	s := &p.shadow
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base != "" {
		return s.base, nil
	}
	pol := p.policy.Load()
	if p.cfg.Shadow == nil || pol == nil {
		return "", errNoShadow
	}
	sh, err := p.seedShadow(ctx, pol.Repo, p.readToken(rule))
	if err != nil {
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err //nolint:wrapcheck // the listen error names the address
	}
	s.srv = &http.Server{Handler: sh, ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	s.base = "http://" + ln.Addr().String()
	return s.base, nil
}

// seedShadow opens the shadow of repo within the proxy's limit, and logs how long it took.
func (p *Proxy) seedShadow(ctx context.Context, repo domain.Repo, token func(context.Context) (string, error)) (Shadow, error) {
	limit := cmp.Or(p.shadow.limit, shadowLimit)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	sh, err := p.cfg.Shadow(ctx, string(repo.Path), token, p.copies(repo))
	p.cfg.Log.Info("shadow seeded", "repo", repo.Path, "took", time.Since(start).Round(time.Millisecond), "err", err)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("copying %s from GitHub took longer than %s, so the Try's task cannot read its repository", repo.Path, limit)
	}
	return sh, err
}

// readToken is the value rule's credential adds for the task's own repository under the newest policy, which for a
// task a Try measures is a read token. None when the policy gives none or withholds it there.
func (p *Proxy) readToken(rule domain.Rule) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		pol := p.policy.Load()
		if pol == nil || !pol.Gives(rule.Credential) || pol.Ungranted.Withholds(rule.Credential, pol.Repo) {
			return "", nil
		}
		return p.value(ctx, pol, valueKey{rule.Credential, ""})
	}
}

// closeShadow stops serving the shadow.
func (p *Proxy) closeShadow() {
	p.shadow.mu.Lock()
	defer p.shadow.mu.Unlock()
	if p.shadow.srv != nil {
		_ = p.shadow.srv.Close()
	}
}
