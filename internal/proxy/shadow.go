package proxy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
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
// /{host}/{GitHub's own path}, and says what the task made on it, with a bundle of the objects it pushed.
type Shadow interface {
	http.Handler
	Made(ctx context.Context) (domain.ShadowMade, error)
	Bundle(ctx context.Context) ([]byte, error)
}

// OpenShadow seeds the shadow of repo, owner/name, reading GitHub with token, and adds saved, what the task made on
// the shadow of an earlier proxy, so a proxy recreated mid-task picks up where that one left off.
type OpenShadow func(ctx context.Context, repo string, token func(context.Context) (string, error), saved domain.ShadowSaved) (Shadow, error)

// shadowState is the one shadow forge of the proxy's task, served on a loopback port once seeded, and what the
// proxy last saved of it.
type shadowState struct {
	mu   sync.Mutex
	srv  *http.Server
	base string
	save sync.Mutex
	last *domain.ShadowSaved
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

// toShadow sends the request to the task's shadow forge in place of the forge, seeding the shadow at the first. A
// write the shadow does not simulate comes back refused with shadow_unsimulated, and is reported as the proxy's own
// refusals are.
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
		if resp.Header.Get("X-Deny-Reason") == string(domain.DenyShadow) {
			go p.report(host, port, domain.Method(r.Method), path, verdict{reason: domain.DenyShadow, rule: rule.Name, advice: tryReadOnly})
		}
		return resp, nil
	})
}

// shadowTransport reaches the shadow on loopback, never through a proxy.
var shadowTransport = &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Minute}

var errNoShadow = errors.New("this proxy has no shadow forge")

// shadowLimit is the longest a seed of a Try's shadow may take: a blobless copy of a large repository takes about a minute.
const shadowLimit = 5 * time.Minute

// shadowAt is the address of the task's shadow, seeded with the read token of rule on the first call from what the
// portal kept of the task's shadow so far. A seed that fails is tried again at the next call.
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
	var kept wire.ShadowMade
	if err := p.call(ctx, http.MethodGet, shadowPath(p.cfg.Task), nil, &kept); err != nil {
		return "", err
	}
	saved := savedOf(kept)
	sh, err := p.seedShadow(ctx, string(pol.Repo.Path), p.readToken(rule), saved)
	if err != nil {
		return "", err
	}
	if !saved.Made.Empty() {
		s.last = &saved
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err //nolint:wrapcheck // the listen error names the address
	}
	s.srv = &http.Server{Handler: p.saving(sh), ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	s.base = "http://" + ln.Addr().String()
	return s.base, nil
}

// seedShadow seeds the shadow of repo within the proxy's limit, and logs how long it took.
func (p *Proxy) seedShadow(ctx context.Context, repo string, token func(context.Context) (string, error), saved domain.ShadowSaved) (Shadow, error) {
	limit := cmp.Or(p.shadow.limit, shadowLimit)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	sh, err := p.cfg.Shadow(ctx, repo, token, saved)
	p.cfg.Log.Info("shadow seeded", "repo", repo, "took", time.Since(start).Round(time.Millisecond), "err", err)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("copying %s from GitHub took longer than %s, so the Try's task cannot read its repository", repo, limit)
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

// saving serves the shadow and, after each call that may have changed it, saves what the task made to the portal
// before the call ends, so the Try page has it whatever happens to the proxy later.
func (p *Proxy) saving(sh Shadow) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sh.ServeHTTP(w, r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			p.saveShadow(r.Context(), sh)
		}
	})
}

// saveShadow sends the portal what the task made when it differs from what the proxy last saved. A save that fails
// is logged and tried again at the next change.
func (p *Proxy) saveShadow(ctx context.Context, sh Shadow) {
	s := &p.shadow
	s.save.Lock()
	defer s.save.Unlock()
	m, err := sh.Made(ctx)
	if err != nil {
		p.cfg.Log.Warn("shadow made", "err", err)
		return
	}
	b, err := sh.Bundle(ctx)
	if err != nil {
		p.cfg.Log.Warn("shadow bundle", "err", err)
		return
	}
	sv := domain.ShadowSaved{Made: m, Bundle: b}
	if s.last != nil && reflect.DeepEqual(*s.last, sv) {
		return
	}
	if err := p.call(ctx, http.MethodPost, shadowPath(p.cfg.Task), savedWire(sv), nil); err != nil {
		p.cfg.Log.Warn("save shadow", "err", err)
		return
	}
	s.last = &sv
}

func shadowPath(task string) string { return "/internal/tasks/" + url.PathEscape(task) + "/shadow" }

// closeShadow stops serving the shadow.
func (p *Proxy) closeShadow() {
	p.shadow.mu.Lock()
	defer p.shadow.mu.Unlock()
	if p.shadow.srv != nil {
		_ = p.shadow.srv.Close()
	}
}

func savedWire(sv domain.ShadowSaved) wire.ShadowMade {
	out := wire.ShadowMade{Branches: []wire.ShadowBranch{}, Pulls: []wire.ShadowPull{}, Bundle: sv.Bundle}
	for _, b := range sv.Made.Branches {
		out.Branches = append(out.Branches, wire.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []domain.ShadowNote) []wire.ShadowNote {
		var w []wire.ShadowNote
		for _, n := range list {
			w = append(w, wire.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return w
	}
	for _, pr := range sv.Made.Pulls {
		out.Pulls = append(out.Pulls, wire.ShadowPull{
			Number: pr.Number, Title: pr.Title, Head: pr.Head, Base: pr.Base, Body: pr.Body, Diff: pr.Diff, SHA: pr.SHA, Created: pr.Created,
			Comments: notes(pr.Comments), Reviews: notes(pr.Reviews),
		})
	}
	return out
}

func savedOf(in wire.ShadowMade) domain.ShadowSaved {
	sv := domain.ShadowSaved{Bundle: in.Bundle}
	for _, b := range in.Branches {
		sv.Made.Branches = append(sv.Made.Branches, domain.ShadowBranch{Name: b.Name, SHA: b.SHA, Subjects: b.Subjects})
	}
	notes := func(list []wire.ShadowNote) []domain.ShadowNote {
		var out []domain.ShadowNote
		for _, n := range list {
			out = append(out, domain.ShadowNote{ID: n.ID, Body: n.Body, State: n.State, At: n.At})
		}
		return out
	}
	for _, pr := range in.Pulls {
		sv.Made.Pulls = append(sv.Made.Pulls, domain.ShadowPull{
			Number: pr.Number, Title: pr.Title, Head: pr.Head, Base: pr.Base, Body: pr.Body, Diff: pr.Diff, SHA: pr.SHA, Created: pr.Created,
			Comments: notes(pr.Comments), Reviews: notes(pr.Reviews),
		})
	}
	return sv
}
