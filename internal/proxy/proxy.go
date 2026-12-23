package proxy

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elazarl/goproxy"

	"github.com/IniZio/moor/internal/domain"
)

// Config wires a proxy. Portal is the portal's address, and Token the proxy's own token for Task. Pass is the
// password clients present in Proxy-Authorization. Upstream verifies upstream servers and takes the system
// roots when nil. CA signs the certificates the proxy shows its clients. TaskToken, which only the desk proxy
// holds, is the task scope's token: the proxy sets it on the task's calls to the portal's task-scope routes. Siblings are
// the addresses of the task's Boxes, which a single-label name resolving to them reaches with no rule and no credential;
// Lookup resolves such a name and defaults to the system resolver. Model says which rules reach a model host and
// defaults to the settings' own mark, domain.Rule.Model; Limit reads those hosts' refusals and defaults to ClaudeLimit.
// Now is the clock the limits read. Handshake is how long a refused tunnel's client has for TLS and a first request.
type Config struct {
	Portal    string
	Task      string
	Token     string
	TaskToken string
	Pass      string
	Poll      time.Duration
	Client    *http.Client
	Upstream  *tls.Config
	CA        *tls.Certificate
	Log       *slog.Logger
	Siblings  []netip.Addr
	Lookup    func(ctx context.Context, host string) ([]netip.Addr, error)
	Model     func(domain.Rule) bool
	Limit     Recogniser
	Now       func() time.Time
	Handshake time.Duration
	// Shadow seeds the shadow forge of a task a Try measures, which then answers the task's calls to GitHub. A proxy
	// without one answers those calls 502.
	Shadow OpenShadow
}

// Proxy enforces the newest policy it read. Until it has read one it refuses everything.
type Proxy struct {
	cfg    Config
	gp     *goproxy.ProxyHttpServer
	http2  *http.Transport
	policy atomic.Pointer[domain.Policy]
	mu     sync.Mutex
	values map[valueKey]cached
	// made holds the pull requests the task made, by node id and by address.
	made map[string]domain.OutputData
	// pulls holds the address of each pull request node id the proxy looked up.
	pulls map[string]string
	// author holds, by pullKey, whether GitHub said the task's account authored the pull request.
	author map[string]bool
	mitm   *goproxy.ConnectAction
	home   *home
	ready  chan struct{}
	once   sync.Once
	limit  limitState
	ended  atomic.Bool
	reads  policyReads
	shadow shadowState
}

// valueKey is a credential and the allowed repository its value is for, empty for the task's own.
type valueKey struct{ credential, repo string }

// cached is a credential's value as read under one policy version and one version of the task's own spec, which the
// task's grants and so its minted tokens come from. Either moving on drops it, so a rotated or revoked value, or a
// narrowed grant, bites at the next request after the proxy reads the new policy. A minted token is read again a
// minute before it expires.
type cached struct {
	version, spec int
	value         domain.CredentialValue
}

// authed marks a CONNECT that presented the password, for the requests read inside its tunnel. container marks one
// the Box redirected from a nested container.
type authed struct {
	container bool
	tunnel    *tunnel
}

func New(cfg Config) *Proxy {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if cfg.Model == nil {
		cfg.Model = domain.Rule.Model
	}
	if cfg.Limit == nil {
		cfg.Limit = ClaudeLimit
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	p := &Proxy{cfg: cfg, values: map[valueKey]cached{}, made: map[string]domain.OutputData{}, pulls: map[string]string{}, author: map[string]bool{}, home: homeOf(cfg), ready: make(chan struct{})}
	gp := goproxy.NewProxyHttpServer()
	gp.ConnectDial = nil
	gp.Logger = slog.NewLogLogger(cfg.Log.Handler(), slog.LevelDebug)
	gp.AllowHTTP2 = true
	gp.Tr = newTransport(cfg.Upstream)
	p.http2 = gp.Tr.Clone()
	p.http2.ForceAttemptHTTP2 = true
	p.mitm = &goproxy.ConnectAction{Action: goproxy.ConnectMitm, TLSConfig: goproxy.TLSConfigFromCA(cfg.CA)}
	gp.OnRequest().HandleConnectFunc(p.connect)
	gp.OnRequest().DoFunc(p.handle)
	p.gp = gp
	return p
}

// Ready is closed once the proxy has read its first policy.
func (p *Proxy) Ready() <-chan struct{} { return p.ready }

// connect decides a tunnel by its host and port. Every covered host is intercepted, so each request in it is judged.
// A tunnel to 443 whose host no rule covers is intercepted too, so each request in it is refused with an answer the
// client shows: a refused CONNECT carries none. It is reported as a tunnel when it closes with no request read in it.
// A tunnel to another port, which may carry no TLS, is refused whole.
// Only a sibling Box is reached as it is.
func (p *Proxy) connect(target string, ctx *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
	r := ctx.Req
	if !p.authorized(r) {
		return answer(needPassword(r)), target
	}
	pol := p.policy.Load()
	if pol == nil {
		return answer(p.notReady(r)), target
	}
	host, port := splitTarget(target)
	if p.sibling(r.Context(), host) {
		return goproxy.OkConnect, target
	}
	covered := len(covering(pol, host, port)) > 0
	if !covered && port != domain.DefaultPort {
		return answer(p.refuse(r, pol, host, port, verdict{reason: domain.DenyHost, entry: domain.AnyText})), target
	}
	t := tunnelOf(r.Context())
	if !covered {
		t.refused(func() {
			p.report(host, port, domain.TunnelMethod, "", verdict{reason: domain.DenyHost, entry: domain.AnyText})
		})
	}
	ctx.UserData = authed{container: fromContainer(r.Context()), tunnel: t}
	return p.mitm, target
}

// answer replies to a CONNECT with resp and closes the connection.
func answer(resp *http.Response) *goproxy.ConnectAction {
	return &goproxy.ConnectAction{Action: goproxy.ConnectHijack, Hijack: func(_ *http.Request, client net.Conn, _ *goproxy.ProxyCtx) {
		resp.Close = true
		_ = resp.Write(client)
		_ = client.Close()
	}}
}

func splitTarget(target string) (string, int) {
	host, portText, err := net.SplitHostPort(target)
	port, perr := strconv.Atoi(portText)
	if err != nil || perr != nil {
		return strings.ToLower(target), 443
	}
	return strings.ToLower(host), port
}

func needPassword(r *http.Request) *http.Response {
	resp := goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusProxyAuthRequired, "the proxy needs its password\n")
	resp.Header.Set("Proxy-Authenticate", "Basic realm=\"task\"")
	return resp
}

// notReady answers while the proxy holds no policy: for good once its task ended, and to be asked again before its first.
func (p *Proxy) notReady(r *http.Request) *http.Response {
	if p.ended.Load() {
		return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusForbidden, "the portal refused this proxy: its task no longer runs\n")
	}
	return goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusServiceUnavailable, "the proxy has not read the task's policy yet, try again\n")
}

// authorized is true when the request presents the proxy's password as Basic credentials.
func (p *Proxy) authorized(r *http.Request) bool {
	h := http.Header{"Authorization": {r.Header.Get("Proxy-Authorization")}}
	_, pass, ok := (&http.Request{Header: h}).BasicAuth()
	return ok && subtle.ConstantTimeCompare([]byte(pass), []byte(p.cfg.Pass)) == 1
}

// handle decides one request, a plain one or one read inside an intercepted tunnel: it refuses what the policy
// does not allow, and adds the credential of the rule that passed it.
func (p *Proxy) handle(r *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
	a, ok := ctx.UserData.(authed)
	if !ok && !p.authorized(r) {
		return r, needPassword(r)
	}
	a.tunnel.requested()
	pol := p.policy.Load()
	if pol == nil {
		return r, p.notReady(r)
	}
	ctx.RoundTripper = goproxy.RoundTripperFunc(p.roundTrip)
	host, port := target(r)
	if p.sibling(r.Context(), host) {
		return r, nil
	}
	path := r.URL.EscapedPath()
	v, gql := judge(r, pol, host, port, path, nested(ctx, r))
	if v.pass == nil {
		return r, p.refuse(r, pol, host, port, v)
	}
	if refused := p.guardPullEdit(passed{ctx, r, pol, host, port, v}, gql); refused != nil {
		return r, refused
	}
	withheld := verdict{reason: domain.DenyForge, rule: v.pass.Name, forge: boundRepo(pol, v.bound)}
	switch {
	case v.copy != nil:
		ctx.RoundTripper = p.toCopy(*v.copy, host, port, path, *v.pass)
	case v.advice != "":
		ctx.RoundTripper = p.refuseAsked(pol, host, port, refusedFetch(verdict{reason: domain.DenyRequest, rule: v.pass.Name}, v.advice, v.forge))
	case pol.Ungranted.Withholds(v.pass.Credential, withheld.forge) && measured(pol) && forgeWrite(r.Method, host, path, gql):
		ctx.RoundTripper = p.refuseUnsent(pol, host, port, withheld)
	case pol.Ungranted.Withholds(v.pass.Credential, withheld.forge):
		ctx.RoundTripper = p.refuseAsked(pol, host, port, withheld)
	}
	p.watchLimit(ctx, host, *v.pass)
	switch {
	case host != githubAPI:
	case gql != nil:
		p.watchIf(ctx, p.graphQLReading(gql))
	default:
		p.watchIf(ctx, p.restReading(r.Method, path))
	}
	return p.pass(ctx, r, pol, host, port, v)
}

// judge decides the request under the policy: a GraphQL one to GitHub's API, or under a rule that lists its
// mutations, by its body, which it gives when it passes. A task a Try
// measures is judged as a real task is. A request that passed and whose credential the policy gives is then marked for
// the copy of the repository it is about, unless a nested container sent it, and any other forge write is refused.
func judge(r *http.Request, pol *domain.Policy, host string, port int, path string, nested bool) (verdict, []byte) {
	v := decide(pol, host, port, domain.Method(r.Method), path)
	var gql []byte
	if github := host == githubAPI; v.pass != nil && (github || v.pass.GraphQLListed) && strings.TrimSuffix(path, "/") == graphQLPath {
		v, gql = judgeRequest(r, pol, *v.pass, github)
	}
	if v.pass == nil || !measured(pol) || pol.Ungranted.Withholds(v.pass.Credential, boundRepo(pol, v.bound)) {
		return v, gql
	}
	if c, ok := copyFor(pol, host, path); ok && !nested {
		v.copy = &c
		return v, gql
	}
	if forgeWrite(r.Method, host, path, gql) {
		return verdict{reason: domain.DenyShadow, rule: v.pass.Name, advice: tryReadOnly}, nil
	}
	return v, gql
}

// nested is true for a request a nested container sent, which gets no credential and no copy.
func nested(ctx *goproxy.ProxyCtx, r *http.Request) bool {
	a, _ := ctx.UserData.(authed)
	return a.container || fromContainer(r.Context())
}

// refuseAsked refuses with refused a call the forge answered 401, since on a 401 git asks for a password it cannot
// have instead of saying why: a fetch of another repository no rule adds a credential for, or a call of a task whose
// forge actions grant nothing. A call the forge answers with no credential, such as a fetch of a public repository,
// passes as it is.
func (p *Proxy) refuseAsked(pol *domain.Policy, host string, port int, refused verdict) goproxy.RoundTripper {
	return goproxy.RoundTripperFunc(func(r *http.Request, ctx *goproxy.ProxyCtx) (*http.Response, error) {
		resp, err := p.roundTrip(r, ctx)
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			return resp, err
		}
		_ = resp.Body.Close()
		return p.refuse(r, pol, host, port, refused), nil
	})
}

// refuse is the proxy's own answer to a request it refuses, reported to the portal beside it: the four lines of a
// missing forge grant or of a request no rule allows, or the 403 with the reason.
func (p *Proxy) refuse(r *http.Request, pol *domain.Policy, host string, port int, v verdict) *http.Response {
	go p.report(host, port, domain.Method(r.Method), r.URL.EscapedPath(), v)
	switch {
	case v.reason == domain.DenyForge:
		return forgeRefused(r, pol, v.forge)
	case (v.reason == domain.DenyHost || v.reason == domain.DenyRequest) && v.advice == "" && r.Method != http.MethodConnect:
		text := domain.HostRefusal(pol.Ungranted.Spec, domain.Method(r.Method), r.URL.Scheme+"://"+r.URL.Host+r.URL.EscapedPath(),
			domain.HostPort{Host: domain.HostPattern(host), Port: port}, r.URL.EscapedPath())
		out := goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusForbidden, text)
		out.Header.Set("X-Deny-Reason", string(v.reason))
		return out
	}
	return deny(r, r.Method, host, port, v)
}

// forgeRefused is the 403 with the four lines that name repo and the grant it lacks.
func forgeRefused(r *http.Request, pol *domain.Policy, repo domain.Repo) *http.Response {
	action, target := forgeCall(r)
	text := domain.ForgeRefusal(repo, pol.Ungranted.Spec, action, target)
	out := goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusForbidden, text)
	out.Header.Set("X-Deny-Reason", string(domain.DenyForge))
	return out
}

// boundRepo is the repository a request's entry bound, the task's own for an entry that bound none.
func boundRepo(pol *domain.Policy, bound string) domain.Repo {
	if bound == "" {
		return pol.Repo
	}
	return domain.Repo{Host: pol.Repo.Host, Path: domain.RepoPath(bound)}
}

// forgeCall names a forge call as a person typed it: a git fetch as the clone of its repository, a push as its push,
// and any other call by its method and address.
func forgeCall(r *http.Request) (action, target string) {
	base, path := r.URL.Scheme+"://"+r.URL.Host, r.URL.EscapedPath()
	for suffix, action := range map[string]string{"/info/refs": "", "/git-upload-pack": "git clone", "/git-receive-pack": "git push"} {
		repo, ok := strings.CutSuffix(path, suffix)
		if !ok {
			continue
		}
		if action == "" {
			action = "git clone"
			if r.URL.Query().Get("service") == "git-receive-pack" {
				action = "git push"
			}
		}
		return action, base + repo
	}
	return r.Method, base + path
}

// pass sends on a request the rule passed: a push only past the push guard, a call to the task's publish, skills or refused route
// with the task token, and any request with the rule's credential for the repository its entry bound. A request from a
// nested container gets neither the task token nor a credential, since it runs code the agent did not write.
func (p *Proxy) pass(ctx *goproxy.ProxyCtx, r *http.Request, pol *domain.Policy, host string, port int, v verdict) (*http.Request, *http.Response) {
	rule, path := *v.pass, r.URL.EscapedPath()
	if r.Method == http.MethodPost && strings.HasSuffix(path, receivePack) {
		resp, push := p.guardPush(r, pol, host, port, path, v)
		if resp != nil {
			return r, resp
		}
		p.watchIf(ctx, branchesPushed(r, push, v.copy != nil))
	}
	if nested(ctx, r) || v.copy != nil {
		return r, nil
	}
	if p.home.is(host, port) && p.home.has(path) {
		r.Header.Set("Authorization", "Bearer "+p.cfg.TaskToken)
	}
	if pol.Ungranted.Withholds(rule.Credential, boundRepo(pol, v.bound)) {
		return withoutPlaceholder(r, rule), nil
	}
	return p.inject(r, pol, rule, v.bound)
}

// judgeRequest reads a GraphQL request's body, at most 64 KiB, and puts it back for the upstream. It gives the body
// of a request it passes. github is true for GitHub's API, whose own rules apply too.
func judgeRequest(r *http.Request, pol *domain.Policy, rule domain.Rule, github bool) (verdict, []byte) {
	refused := verdict{reason: domain.DenyGraphQL, rule: rule.Name}
	if r.Method != http.MethodPost || r.Body == nil {
		refused.detail = "a GraphQL request is a POST with a body"
		return refused, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxGraphQL+1))
	_ = r.Body.Close()
	if err != nil {
		refused.detail = "the GraphQL body could not be read"
		return refused, nil
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	if reason, detail, ok := judgeGraphQL(body, rule.GraphQLMutations, pol, github); !ok {
		return verdict{reason: reason, detail: detail, rule: rule.Name}, nil
	}
	return verdict{pass: &rule}, body
}

// inject adds the rule's credential for the repository the entry bound when the policy gives it. The value replaces
// the header the rule names, so a placeholder the client sent there never goes on. A placeholder left in any other
// header is refused.
func (p *Proxy) inject(r *http.Request, pol *domain.Policy, rule domain.Rule, bound string) (*http.Request, *http.Response) {
	if rule.Credential == "" {
		return r, nil
	}
	if strings.EqualFold(bound, string(pol.Repo.Path)) {
		bound = ""
	}
	if pol.Gives(rule.Credential) {
		v, err := p.value(r.Context(), pol, valueKey{rule.Credential, bound})
		if err != nil {
			p.cfg.Log.Warn("credential value", "credential", rule.Credential, "err", err)
			body := "the proxy could not read credential " + strconv.Quote(rule.Credential)
			if refused := (*refusedError)(nil); errors.As(err, &refused) && refused.reason != "" {
				body += ": " + refused.reason
			}
			return r, goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, body+"\n")
		}
		setCredential(r, rule.Inject, v)
	}
	if name, ok := carries(r.Header, rule.Placeholder()); ok {
		body := fmt.Sprintf("the request carries the placeholder of rule %q in its %s header, which the rule does not fill: "+
			"set the credential, or point the rule's inject at that header\n", rule.Name, name)
		return r, goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusBadGateway, body)
	}
	return r, nil
}

// withoutPlaceholder drops the header that carries the rule's placeholder from a request whose credential the task is
// not granted, so the forge answers it as it answers anyone: a public repository's read passes.
func withoutPlaceholder(r *http.Request, rule domain.Rule) *http.Request {
	if name, ok := carries(r.Header, rule.Placeholder()); ok {
		r.Header.Del(name)
	}
	return r
}

func setCredential(r *http.Request, in domain.Inject, v string) {
	switch in := in.(type) {
	case domain.HeaderInject:
		r.Header.Set(in.Name, strings.ReplaceAll(in.Form, domain.SecretMark, v))
	case domain.BasicInject:
		r.SetBasicAuth(in.User, v)
	}
}

// carries names the first header whose value holds the placeholder.
func carries(h http.Header, placeholder string) (string, bool) {
	for name, vals := range h {
		for _, v := range vals {
			if strings.Contains(v, placeholder) || strings.Contains(decodedBasic(v), placeholder) {
				return name, true
			}
		}
	}
	return "", false
}

// decodedBasic is the user and password of a Basic value, empty for any other value.
func decodedBasic(v string) string {
	rest, ok := strings.CutPrefix(v, "Basic ")
	if !ok {
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if err != nil {
		return ""
	}
	return string(b)
}

// target is the request's host and port, the port from its scheme when the address names none.
func target(r *http.Request) (string, int) {
	port, err := strconv.Atoi(r.URL.Port())
	if err != nil {
		port = 80
		if r.URL.Scheme == "https" {
			port = 443
		}
	}
	return strings.ToLower(r.URL.Hostname()), port
}

// deny is the 403 a refused request gets, with the reason in its X-Deny-Reason header, and the detail, which
// names GraphQL fields and a repository at most, in X-Deny-Detail and the body.
func deny(r *http.Request, method, host string, port int, v verdict) *http.Response {
	detail := ""
	if v.detail != "" {
		detail = ": " + v.detail
	}
	body := fmt.Sprintf("The organisation's policy refused %s %s:%d (%s%s).\n", method, host, port, v.reason, detail)
	if v.advice != "" {
		body += v.advice + "\n"
	} else if v.reason != domain.DenyMerge && v.reason != domain.DenyPush && v.reason != domain.DenyProtected {
		body += "The task does not wait for this. A person may allow it on the task's page, and a later attempt then passes.\n"
	}
	resp := goproxy.NewResponse(r, "text/plain; charset=utf-8", http.StatusForbidden, body)
	resp.Header.Set("X-Deny-Reason", string(v.reason))
	if v.detail != "" {
		resp.Header.Set("X-Deny-Detail", v.detail)
	}
	return resp
}
