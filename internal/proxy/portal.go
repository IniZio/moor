package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// Run reads the task's policy now and then every Poll until ctx ends. A failed read keeps the policy the
// proxy last read.
func (p *Proxy) Run(ctx context.Context) {
	tick := time.NewTicker(p.cfg.Poll)
	defer tick.Stop()
	defer p.closeShadow()
	for {
		if err := p.Refresh(ctx); err != nil {
			p.cfg.Log.Warn("policy", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// errBadToken is the portal refusing the proxy's token, as it does once the task stops running.
var errBadToken = errors.New("the portal refused the proxy's token")

// policyReads orders each policy read's result after the token refusals the portal answered while it was in
// flight, counted in drops.
type policyReads struct {
	mu    sync.Mutex
	drops int
}

// errEndedWhileRead is a policy the portal answered before it refused the proxy's token to a later read.
var errEndedWhileRead = errors.New("the portal refused the proxy's token while this policy read was in flight")

// Refresh reads the task's policy once. A refused token drops the policy, so the proxy refuses everything, and
// a read begun before the drop that lands after it is discarded.
func (p *Proxy) Refresh(ctx context.Context) error {
	p.reads.mu.Lock()
	drops := p.reads.drops
	p.reads.mu.Unlock()
	var w wire.Policy
	err := p.call(ctx, http.MethodGet, "/internal/policy/"+url.PathEscape(p.cfg.Task), nil, &w)
	p.reads.mu.Lock()
	defer p.reads.mu.Unlock()
	if err != nil {
		if errors.Is(err, errBadToken) {
			p.reads.drops++
			p.ended.Store(true)
			p.policy.Store(nil)
		}
		return err
	}
	pol, err := policyOf(w)
	if err != nil {
		return err
	}
	if p.reads.drops != drops {
		return errEndedWhileRead
	}
	p.ended.Store(false)
	p.keepNewest(&pol)
	return nil
}

// keepNewest stores pol unless the proxy holds a newer settings or spec version: a read that began before another
// one and landed after it must not put an older policy back. Applying a task's spec moves only its spec version.
func (p *Proxy) keepNewest(pol *domain.Policy) {
	old := p.policy.Load()
	if old != nil && older(pol, old) {
		return
	}
	p.policy.Store(pol)
	if old == nil || old.Version != pol.Version {
		p.cfg.Log.Info("policy", "version", pol.Version, "rules", len(pol.Rules))
	}
	p.once.Do(func() { close(p.ready) })
}

// older is a read behind have on the settings version or on the spec version, which an Apply moves alone.
func older(pol, have *domain.Policy) bool {
	return have.Version > pol.Version || have.SpecVersion > pol.SpecVersion
}

func ungrantedOf(u *wire.Ungranted) domain.Ungranted {
	if u == nil {
		return domain.Ungranted{}
	}
	out := domain.Ungranted{Spec: domain.SpecName(u.Spec), Box: domain.BoxName(u.Box), Credentials: append(slices.Clone(u.Credentials), u.GrantedOnly...)}
	for _, r := range u.Granted {
		out.Granted = append(out.Granted, domain.Repo{Host: domain.RepoHost(r.Host), Path: domain.RepoPath(r.Path)})
	}
	return out
}

func pushesOf(list []wire.PushTarget) []domain.PushTarget {
	var out []domain.PushTarget
	for _, t := range list {
		out = append(out, domain.PushTarget{Repo: domain.Repo{Host: domain.RepoHost(t.Host), Path: domain.RepoPath(t.Path)}, DefaultBranch: t.DefaultBranch})
	}
	return out
}

func defaultPushesOf(list []wire.DefaultPush) []domain.DefaultPush {
	var out []domain.DefaultPush
	for _, g := range list {
		d := domain.DefaultPush{Repo: domain.Repo{Host: domain.RepoHost(g.Host), Path: domain.RepoPath(g.Path)}, Paths: slices.Clone(g.Paths), Only: g.Only}
		for _, r := range g.Rules {
			d.Rules = append(d.Rules, domain.PushRule{Branches: slices.Clone(r.Branches), Paths: slices.Clone(r.Paths)})
		}
		out = append(out, d)
	}
	return out
}

func apiGrantsOf(list []wire.APIGrant) []domain.APIGrant {
	var out []domain.APIGrant
	for _, g := range list {
		d := domain.APIGrant{Repo: domain.Repo{Host: domain.RepoHost(g.Host), Path: domain.RepoPath(g.Path)}}
		for _, a := range g.Actions {
			d.Actions = append(d.Actions, domain.ForgeAction(a))
		}
		out = append(out, d)
	}
	return out
}

func domainRepos(ws []wire.Repo) []domain.Repo {
	var out []domain.Repo
	for _, a := range ws {
		out = append(out, domain.Repo{Host: domain.RepoHost(a.Host), Path: domain.RepoPath(a.Path)})
	}
	return out
}

// policyOf reads the portal's answer with the settings document's own parsers.
func policyOf(w wire.Policy) (domain.Policy, error) {
	p := domain.Policy{
		Version: w.Version, Repo: domain.Repo{Host: domain.RepoHost(w.Repo.Host), Path: domain.RepoPath(w.Repo.Path)},
		Set: map[string]bool{}, DefaultBranch: w.DefaultBranch, ReadOnly: w.ReadOnly, SpecVersion: w.SpecVersion,
	}
	for _, b := range w.ProtectedBranches {
		pat, err := domain.ParseBranchPattern(b)
		if err != nil {
			return domain.Policy{}, fmt.Errorf("policy v%d protected branch: %w", w.Version, err)
		}
		p.ProtectedBranches = append(p.ProtectedBranches, pat)
	}
	p.Allowed, p.LeftOut = domainRepos(w.Allowed), domainRepos(w.LeftOut)
	p.Ungranted = ungrantedOf(w.Ungranted)
	p.Pushes = pushesOf(w.Pushes)
	p.DefaultPush = defaultPushesOf(w.DefaultPush)
	p.NoOwnPush = w.NoOwnPush
	p.OwnPulls = slices.Clone(w.OwnPulls)
	p.APIGrants = apiGrantsOf(w.APIGrants)
	p.Copies = copiesOf(w)
	for _, wr := range w.Rules {
		r, err := ruleOf(wr)
		if err != nil {
			return domain.Policy{}, fmt.Errorf("policy v%d rule %q: %w", w.Version, wr.Name, err)
		}
		p.Rules = append(p.Rules, r)
		if wr.Set && wr.Credential != "" {
			p.Set[wr.Credential] = true
		}
	}
	return p, nil
}

// copiesOf is the list of copies the portal sent.
func copiesOf(w wire.Policy) []domain.Copy {
	var out []domain.Copy
	for _, c := range w.Copies {
		out = append(out, domain.Copy{
			Repo: domain.Repo{Host: domain.RepoHost(c.Repo.Host), Path: domain.RepoPath(c.Repo.Path)},
			Ref:  c.Ref, Commit: domain.Commit(c.Commit), PullRequests: domain.AreaAccess(c.PullRequests),
		})
	}
	return out
}

func ruleOf(w wire.PolicyRule) (domain.Rule, error) {
	r := domain.Rule{Name: w.Name, Credential: w.Credential, GraphQLMutations: w.GraphQLMutations, GraphQLListed: w.GraphQLListed}
	for _, h := range w.Hosts {
		hp, err := domain.ParseHostPort(h)
		if err != nil {
			return domain.Rule{}, fmt.Errorf("host: %w", err)
		}
		r.Hosts = append(r.Hosts, hp)
	}
	var err error
	if len(w.Allow) == 1 && w.Allow[0] == domain.AnyText {
		r.Allow.Any = true
	} else if r.Allow.Entries, err = entriesOf(w.Allow); err != nil {
		return domain.Rule{}, err
	}
	if r.Ask, err = entriesOf(w.Ask); err != nil {
		return domain.Rule{}, err
	}
	if w.Inject != nil && w.Inject.BasicUser != "" {
		r.Inject = domain.BasicInject{User: w.Inject.BasicUser}
	} else if w.Inject != nil {
		r.Inject = domain.HeaderInject{Name: w.Inject.Header, Form: w.Inject.Form}
	}
	return r, nil
}

func entriesOf(lines []string) ([]domain.Entry, error) {
	out := make([]domain.Entry, 0, len(lines))
	for _, l := range lines {
		e, err := domain.ParseEntry(l)
		if err != nil {
			return nil, fmt.Errorf("entry: %w", err)
		}
		out = append(out, e)
	}
	return out, nil
}

// value is what the key's credential adds for its repository under pol, read from the portal when the proxy holds none
// read under its version and spec version, or holds a token about to expire.
func (p *Proxy) value(ctx context.Context, pol *domain.Policy, key valueKey) (string, error) {
	p.mu.Lock()
	c, ok := p.values[key]
	p.mu.Unlock()
	fresh := c.value.Expires.IsZero() || time.Until(c.value.Expires) > time.Minute
	if ok && c.version == pol.Version && c.spec == pol.SpecVersion && fresh {
		return c.value.Value, nil
	}
	var out wire.ValueReply
	in := wire.ValueRequest{Task: p.cfg.Task, Credential: key.credential, Repository: key.repo}
	if err := p.call(ctx, http.MethodPost, "/internal/credentials/value", in, &out); err != nil {
		return "", err
	}
	p.mu.Lock()
	p.values[key] = cached{version: pol.Version, spec: pol.SpecVersion, value: domain.CredentialValue{Value: out.Value, Expires: out.Expires}}
	p.mu.Unlock()
	return out.Value, nil
}

// report tells the portal about a refused request. It runs beside the refusal, which never waits for it. The
// path goes without its query, and the detail names GraphQL fields at most.
func (p *Proxy) report(host string, port int, method domain.Method, path string, v verdict) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	in := wire.BlockedReport{
		Task: p.cfg.Task, Host: host, Port: port, Method: string(method), Path: reportPath(path),
		Rule: v.rule, Entry: v.entry, Reason: string(v.reason), Detail: v.detail,
	}
	if v.advice != "" {
		in.Detail = v.advice
	}
	if err := p.call(ctx, http.MethodPost, "/internal/blocked", in, nil); err != nil {
		p.cfg.Log.Warn("report blocked request", "host", host, "err", err)
	}
}

// reportPath is the path as a blocked request keeps it: at most 512 bytes, with no control character.
func reportPath(path string) string {
	if len(path) > 512 || strings.ContainsFunc(path, unicode.IsControl) {
		return ""
	}
	return path
}

func (p *Proxy) call(ctx context.Context, method, path string, body, out any) error {
	_, err := p.exchange(ctx, method, path, body, out)
	return err
}

// exchange is call, and gives the status of the answer when it is a success. A 204 has no body to decode into out.
func (p *Proxy) exchange(ctx context.Context, method, path string, body, out any) (int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("portal %s: %w", path, err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.cfg.Portal+path, r)
	if err != nil {
		return 0, fmt.Errorf("portal %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(wire.PushRulesHeader, "1")
	resp, err := p.cfg.Client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("portal %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return 0, fmt.Errorf("portal %s: %w", path, errBadToken)
	case resp.StatusCode/100 == 4:
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return resp.StatusCode, &refusedError{path: path, status: resp.Status, code: resp.StatusCode, body: raw, reason: reasonOf(bytes.NewReader(raw))}
	case resp.StatusCode >= 300:
		return resp.StatusCode, fmt.Errorf("portal %s: %s", path, resp.Status)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(out); err != nil {
		return 0, fmt.Errorf("portal %s: %w", path, err)
	}
	return resp.StatusCode, nil
}

// maxReply bounds a portal answer: the largest is the task's saved shadow, whose bundle is at most 50 MiB, base64
// in JSON, beside its diffs.
const maxReply = 96 << 20

// refusedError is the portal refusing a call with a 4xx, the reason it gave, and the first 512 bytes of its answer.
type refusedError struct {
	path, status, reason string
	code                 int
	body                 []byte
}

func (e *refusedError) Error() string {
	return strings.TrimSuffix(fmt.Sprintf("portal %s: %s: %s", e.path, e.status, e.reason), ": ")
}

// reasonOf is a refusal's first line, short and with no control character, fit for the proxy's own answer.
func reasonOf(body io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(body, 512))
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line))
}
