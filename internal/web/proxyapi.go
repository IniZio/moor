package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// ProxyAPI answers a task's proxies. The token names the task and the proxy, and each call with a token
// that is not the task's, or of a task that no longer runs, fails with domain.ErrBadToken. says is what the proxy
// states it understands, as one of an earlier release states none.
type ProxyAPI interface {
	Policy(ctx context.Context, task domain.TaskID, token string, says domain.ProxyUnderstands) (domain.Policy, error)
	// Value takes the repository, owner/name, that the request's entry bound when it is not the task's own.
	Value(ctx context.Context, task domain.TaskID, token, credential, repository string, pushRules bool) (domain.CredentialValue, error)
	Blocked(ctx context.Context, task domain.TaskID, token string, h domain.BlockedHit) error
	Output(ctx context.Context, task domain.TaskID, token string, d domain.OutputData) error
	ModelLimit(ctx context.Context, task domain.TaskID, token string, l task.Limit) error
	// SaveShadow keeps what the task a Try measures, whose Box egress proxy holds token and serves its shadow forge,
	// has made there so far, refusing a save that has less than the kept one with domain.ErrShadowShrinks.
	SaveShadow(ctx context.Context, task domain.TaskID, token string, sv domain.ShadowSaved) error
	// ShadowSaved is what that proxy last saved, for a proxy recreated mid-task to seed its shadow with.
	ShadowSaved(ctx context.Context, task domain.TaskID, token string) (domain.ShadowSaved, error)
	// LoadCopy is the copy of repo that the arm of the task holds, when its version is above after, and whether it is.
	// The task's Box egress proxy holds token, and repo is the task's own or one its row names.
	LoadCopy(ctx context.Context, task domain.TaskID, token string, repo domain.Repo, after int64) (domain.CopySaved, bool, error)
	// SaveCopy stores c as the version after read of the copy of repo, as the store of copies says.
	SaveCopy(ctx context.Context, task domain.TaskID, token string, repo domain.Repo, read int64, c domain.CopySaved) (int64, error)
	// CopyOpened notes on the task's page that its proxy opened its copy of repo, which is the task's own or one its
	// row names on GitHub, in the time and the size that o says.
	CopyOpened(ctx context.Context, task domain.TaskID, token string, repo domain.Repo, o domain.CopyOpened) error
	// ShadowMade is what the task would have created on GitHub, as its proxy last saved it.
	ShadowMade(ctx context.Context, task domain.TaskID) (domain.ShadowMade, error)
	// CopyMade is what the arm run holds in its copy of repo, nothing when it holds none.
	CopyMade(ctx context.Context, arm domain.TaskID, repo domain.Repo) (domain.ShadowMade, error)
}

const maxProxyBody = 4 << 10

// proxyRoutes are the routes a task's proxies call with their token. They sit outside the person and
// cross-origin checks: no browser calls them.
func (s *server) proxyRoutes(r chi.Router) {
	if s.deps.Proxies == nil {
		return
	}
	r.Get("/internal/policy/{task}", s.proxyPolicy)
	r.Post("/internal/credentials/value", s.proxyValue)
	r.Post("/internal/blocked", s.proxyBlocked)
	r.Post("/internal/tasks/{id}/outputs", s.proxyOutput)
	r.Post("/internal/tasks/{id}/model-limit", s.proxyModelLimit)
	r.Post("/internal/tasks/{id}/shadow", s.proxySaveShadow)
	r.Get("/internal/tasks/{id}/shadow", s.proxyShadow)
	r.Get("/internal/tasks/{id}/copies/{host}/{owner}/{name}", s.proxyCopy)
	r.Put("/internal/tasks/{id}/copies/{host}/{owner}/{name}", s.proxySaveCopy)
	r.Post("/internal/tasks/{id}/copies/{host}/{owner}/{name}/opened", s.proxyCopyOpened)
}

// judgesPushRules is true when the calling proxy states it judges push rules.
func judgesPushRules(r *http.Request) bool {
	return r.Header.Get(wire.PushRulesHeader) == "1"
}

// understands is what the calling proxy states it understands.
func understands(r *http.Request) domain.ProxyUnderstands {
	return domain.ProxyUnderstands{PushRules: judgesPushRules(r), Copies: r.Header.Get(wire.CopiesHeader) == "1"}
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func proxyError(w http.ResponseWriter, r *http.Request, err error) {
	var refused *domain.RefusedError
	switch {
	case errors.As(err, &refused):
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		http.Error(w, refused.Reason, http.StatusFailedDependency)
	case errors.Is(err, domain.ErrBadToken):
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		http.Error(w, "not a proxy of this task", http.StatusUnauthorized)
	case errors.Is(err, domain.ErrShadowShrinks):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "no such credential for this proxy", http.StatusNotFound)
	case errors.Is(err, domain.ErrBadSettings):
		http.Error(w, "the report is not a blocked request", http.StatusBadRequest)
	default:
		serverError(w, r, err)
	}
}

func (s *server) proxyPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := s.deps.Proxies.Policy(r.Context(), domain.TaskID(chi.URLParam(r, "task")), bearer(r), understands(r))
	if err != nil {
		proxyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, policyOf(p))
}

func defaultPushesOf(list []domain.DefaultPush) []wire.DefaultPush {
	var out []wire.DefaultPush
	for _, g := range list {
		w := wire.DefaultPush{Host: string(g.Repo.Host), Path: string(g.Repo.Path), Paths: g.Paths, Only: g.Only}
		for _, r := range g.Rules {
			w.Rules = append(w.Rules, wire.PushRule{Branches: r.Branches, Paths: r.Paths})
		}
		out = append(out, w)
	}
	return out
}

func policyOf(p domain.Policy) wire.Policy {
	out := wire.Policy{
		Version: p.Version, Repo: wire.Repo{Host: string(p.Repo.Host), Path: string(p.Repo.Path)},
		Rules: make([]wire.PolicyRule, len(p.Rules)), DefaultBranch: p.DefaultBranch, ReadOnly: p.ReadOnly, SpecVersion: p.SpecVersion,
	}
	for _, b := range p.ProtectedBranches {
		out.ProtectedBranches = append(out.ProtectedBranches, string(b))
	}
	for _, a := range p.Allowed {
		out.Allowed = append(out.Allowed, wire.Repo{Host: string(a.Host), Path: string(a.Path)})
	}
	out.Ungranted = ungrantedOf(p.Ungranted)
	for _, t := range p.Pushes {
		out.Pushes = append(out.Pushes, wire.PushTarget{Host: string(t.Repo.Host), Path: string(t.Repo.Path), DefaultBranch: t.DefaultBranch})
	}
	out.DefaultPush = defaultPushesOf(p.DefaultPush)
	out.NoOwnPush = p.NoOwnPush
	out.OwnPulls = p.OwnPulls
	out.Copies = policyCopiesOf(p.Copies)
	for i, r := range p.Rules {
		w := wire.PolicyRule{Name: r.Name, Credential: r.Credential, Set: p.Set[r.Credential], GraphQLMutations: r.GraphQLMutations, GraphQLListed: r.GraphQLListed, Allow: entryTexts(r.Allow.Entries), Ask: entryTexts(r.Ask)}
		for _, h := range r.Hosts {
			w.Hosts = append(w.Hosts, h.String())
		}
		if r.Allow.Any {
			w.Allow = []string{domain.AnyText}
		}
		switch in := r.Inject.(type) {
		case domain.HeaderInject:
			w.Inject = &wire.Inject{Header: in.Name, Form: in.Form}
		case domain.BasicInject:
			w.Inject = &wire.Inject{BasicUser: in.User}
		}
		out.Rules[i] = w
	}
	return out
}

func policyCopiesOf(list []domain.Copy) []wire.PolicyCopy {
	var out []wire.PolicyCopy
	for _, c := range list {
		out = append(out, wire.PolicyCopy{
			Repo: wire.Repo{Host: string(c.Repo.Host), Path: string(c.Repo.Path)}, Ref: c.Ref, Commit: string(c.Commit), PullRequests: string(c.PullRequests),
		})
	}
	return out
}

func ungrantedOf(u domain.Ungranted) *wire.Ungranted {
	if len(u.Credentials) == 0 && u.Spec == "" {
		return nil
	}
	out := &wire.Ungranted{Spec: string(u.Spec)}
	if len(u.Granted) == 0 {
		out.Credentials = u.Credentials
		return out
	}
	out.GrantedOnly = u.Credentials
	for _, r := range u.Granted {
		out.Granted = append(out.Granted, wire.Repo{Host: string(r.Host), Path: string(r.Path)})
	}
	return out
}

func entryTexts(list []domain.Entry) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.String()
	}
	return out
}

func decodeProxy(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProxyBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		http.Error(w, "the body is not what this route takes", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *server) proxyValue(w http.ResponseWriter, r *http.Request) {
	var in wire.ValueRequest
	if !decodeProxy(w, r, &in) {
		return
	}
	if in.Repository != "" {
		repo, err := domain.ParseRepo(in.Repository)
		if err != nil || repo.Host != domain.DefaultRepoHost {
			http.Error(w, "the repository is not owner/name", http.StatusBadRequest)
			return
		}
		in.Repository = string(repo.Path)
	}
	v, err := s.deps.Proxies.Value(r.Context(), domain.TaskID(in.Task), bearer(r), in.Credential, in.Repository, judgesPushRules(r))
	if err != nil {
		proxyError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, wire.ValueReply{Value: v.Value, Expires: v.Expires})
}

func (s *server) proxyBlocked(w http.ResponseWriter, r *http.Request) {
	var in wire.BlockedReport
	if !decodeProxy(w, r, &in) {
		return
	}
	h := domain.BlockedHit{
		Host: in.Host, Port: in.Port, Method: domain.Method(in.Method), Path: in.Path,
		Rule: in.Rule, Entry: in.Entry, Reason: domain.DenyReason(in.Reason), Detail: in.Detail,
	}
	if err := s.deps.Proxies.Blocked(r.Context(), domain.TaskID(in.Task), bearer(r), h); err != nil {
		proxyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) proxyOutput(w http.ResponseWriter, r *http.Request) {
	var in wire.OutputReport
	if !decodeProxy(w, r, &in) {
		return
	}
	d, err := domain.ParseOutput(domain.OutputData{Kind: domain.OutputKind(in.Kind), URL: in.URL, Title: in.Title, Draft: in.Draft})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.deps.Proxies.Output(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), d); err != nil {
		proxyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) proxyModelLimit(w http.ResponseWriter, r *http.Request) {
	var in wire.ModelLimitReport
	if !decodeProxy(w, r, &in) {
		return
	}
	if !in.Cleared && !hostName(in.Host) {
		http.Error(w, "the host is not a host name", http.StatusBadRequest)
		return
	}
	l := task.Limit{Host: in.Host, Until: in.Until, Cleared: in.Cleared}
	if err := s.deps.Proxies.ModelLimit(r.Context(), domain.TaskID(chi.URLParam(r, "id")), bearer(r), l); err != nil {
		proxyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func hostName(h string) bool {
	return h != "" && len(h) <= 253 && !strings.ContainsFunc(h, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune(".-:[]", c)
	})
}
