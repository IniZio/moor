package main

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
	"github.com/IniZio/moor/internal/wire"
)

// tokens mints the token of each proxy of a task. A token is the proxy's kind and an HMAC of the kind and
// the task under a key drawn from the portal's secret key, so every replica checks it with no table.
type tokens struct{ key []byte }

func newTokens(secret []byte) tokens {
	key, err := hkdf.Key(sha256.New, secret, nil, "moor proxy tokens", 32)
	if err != nil {
		panic(fmt.Sprintf("proxy token key: %v", err)) // only a key length past HKDF's limit fails, and 32 is not
	}
	return tokens{key: key}
}

func (t tokens) sum(task domain.TaskID, kind domain.ProxyKind) []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte(string(kind) + "\x00" + string(task)))
	return mac.Sum(nil)
}

func (t tokens) mint(task domain.TaskID, kind domain.ProxyKind) string {
	return string(kind) + "." + base64.RawURLEncoding.EncodeToString(t.sum(task, kind))
}

// screenKey signs the addresses of Box screens, apart from every other token the secret key makes.
func (t tokens) screenKey() []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte("box screen addresses"))
	return mac.Sum(nil)
}

// signFile lets anyone read the file at path of version n of task until expiry: the expiry and the MAC of the four.
func (t tokens) signFile(task domain.TaskID, n int, path string, expiry time.Time) (exp, sig string) {
	exp = strconv.FormatInt(expiry.Unix(), 10)
	return exp, base64.RawURLEncoding.EncodeToString(t.fileSum(task, n, path, exp))
}

func (t tokens) signedFile(task domain.TaskID, n int, path, exp, sig string, now time.Time) bool {
	unix, err := strconv.ParseInt(exp, 10, 64)
	got, errSig := base64.RawURLEncoding.DecodeString(sig)
	return err == nil && errSig == nil && now.Before(time.Unix(unix, 0)) && hmac.Equal(got, t.fileSum(task, n, path, exp))
}

func (t tokens) fileSum(task domain.TaskID, n int, path, exp string) []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte("result file\x00" + string(task) + "\x00" + strconv.Itoa(n) + "\x00" + path + "\x00" + exp))
	return mac.Sum(nil)
}

// verify says which proxy of task the token belongs to.
func (t tokens) verify(task domain.TaskID, token string) (domain.ProxyKind, bool) {
	kind, sig, _ := strings.Cut(token, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	k := domain.ProxyKind(kind)
	return k, err == nil && k.Valid() && hmac.Equal(got, t.sum(task, k))
}

// access is what task.start tells a task's proxies: the portal's address and their two tokens.
func (t tokens) access(portal string) func(domain.Task) wire.ProxyAccess {
	return func(task domain.Task) wire.ProxyAccess {
		return wire.ProxyAccess{Portal: portal, BoxToken: t.mint(task.ID, domain.BoxProxy), DeskToken: t.mint(task.ID, domain.DeskProxy)}
	}
}

// proxyAPI answers a task's proxies while the task runs. The token says which proxy asks.
type proxyAPI struct {
	tokens   tokens
	svc      *settings.Service
	specs    *repospec.Service
	db       *store.Store
	portal   domain.Rule
	hub      *githubApp
	tasks    *task.Service
	reads    *readSets
	log      *slog.Logger
	lacks    *lackLog
	branches *branchCache
}

//nolint:revive // the proxy answers from each source a policy merges: settings, repo specs, the store and the forge
func newProxyAPI(cfg config, svc *settings.Service, specs *repospec.Service, db *store.Store, hub *githubApp, tasks *task.Service, reads *readSets) proxyAPI {
	return proxyAPI{
		tokens: newTokens(cfg.secretKey), svc: svc, specs: specs, db: db, portal: portalRule(cfg.publicURL), hub: hub, tasks: tasks, reads: reads, log: slog.Default(), lacks: newLackLog(slog.Default()),
		branches: newBranchCache(hub.DefaultBranch, slog.Default()),
	}
}

// portalRule lets the desk reach the portal at its public address.
func portalRule(public string) domain.Rule {
	u, err := url.Parse(public)
	if err != nil || u.Hostname() == "" {
		return domain.Rule{}
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = 443
		if u.Scheme == "http" {
			port = 80
		}
	}
	return domain.AnyRequest("portal", domain.HostPattern(strings.ToLower(u.Hostname())), port)
}

// portalHost is the host of the portal's public address, empty when it has none.
func portalHost(public string) domain.HostPattern {
	if r := portalRule(public); len(r.Hosts) > 0 {
		return r.Hosts[0].Host
	}
	return ""
}

// kind says which proxy of a running task, or a done one that keeps its session, the token is, and the task.
func (a proxyAPI) kind(ctx context.Context, task domain.TaskID, token string) (domain.ProxyKind, domain.Task, error) {
	kind, ok := a.tokens.verify(task, token)
	if !ok {
		return "", domain.Task{}, fmt.Errorf("the token is not of task %s: %w", task, domain.ErrBadToken)
	}
	t, err := a.db.Load(ctx, task)
	kept := false
	if err == nil {
		kept, err = keepsSession(ctx, a.db, t)
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return "", domain.Task{}, fmt.Errorf("no task %s: %w", task, domain.ErrBadToken)
	case err != nil:
		return "", domain.Task{}, fmt.Errorf("task %s: %w", task, err)
	case !kept:
		return "", domain.Task{}, fmt.Errorf("task %s is %s: %w", task, t.State, domain.ErrBadToken)
	}
	return kind, t, nil
}

// keepsSession tells whether t's agent still has its session now, as domain.Task.KeepsSession says.
func keepsSession(ctx context.Context, db *store.Store, t domain.Task) (bool, error) {
	newer := false
	if t.State == domain.Done {
		var err error
		if newer, err = db.HasNewer(ctx, t); err != nil {
			return false, fmt.Errorf("look for a newer run of %s: %w", t.ID, err)
		}
	}
	return t.KeepsSession(time.Now(), newer), nil
}

// build is the warm build the token names while it builds. A build has a Box egress proxy and no other.
func (a proxyAPI) build(ctx context.Context, id domain.TaskID, token string) (domain.WarmRow, error) {
	if kind, ok := a.tokens.verify(id, token); !ok || kind != domain.BoxProxy {
		return domain.WarmRow{}, domain.ErrBadToken
	}
	rows, err := a.db.WarmBuilds(ctx)
	if err != nil {
		return domain.WarmRow{}, err //nolint:wrapcheck // the store names what it read
	}
	for _, r := range rows {
		if r.Build() == id {
			return r, nil
		}
	}
	return domain.WarmRow{}, fmt.Errorf("warm build %s is not building: %w", id, domain.ErrBadToken)
}

// held is the held Box the token names while its row lives and is not deleted. A held Box has a Box egress proxy and no other.
func (a proxyAPI) held(ctx context.Context, key domain.TaskID, token string) (domain.Box, error) {
	if kind, ok := a.tokens.verify(key, token); !ok || kind != domain.BoxProxy {
		return domain.Box{}, domain.ErrBadToken
	}
	b, err := a.db.BoxByKey(ctx, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Box{}, fmt.Errorf("no held Box %s: %w", key, domain.ErrBadToken)
	case err != nil:
		return domain.Box{}, err //nolint:wrapcheck // the store names the Box
	case b.State == domain.HeldBoxDeleted:
		return domain.Box{}, fmt.Errorf("held Box %s is deleted: %w", key, domain.ErrBadToken)
	}
	return b, nil
}

func (a proxyAPI) heldPolicy(ctx context.Context, key domain.TaskID, token string) (domain.Policy, error) {
	if _, err := a.held(ctx, key, token); err != nil {
		return domain.Policy{}, err
	}
	p, err := a.svc.HeldPolicy(ctx)
	return p.WithPreset(), err //nolint:wrapcheck // the web branches on the service's own errors
}

func (a proxyAPI) buildPolicy(ctx context.Context, id domain.TaskID, token string) (domain.Policy, error) {
	w, err := a.build(ctx, id, token)
	if err != nil {
		return domain.Policy{}, err
	}
	reads, err := a.reads.For(ctx, domain.RepoSettings(w.Repo), "")
	if err != nil {
		return domain.Policy{}, err
	}
	p, err := a.svc.BuildPolicy(ctx, reads)
	p.DefaultBranch = w.Branch
	return p.WithPreset(), err
}

// kindFor is kind, with the task as a proxy that judges no push rule must be given it when pushRules is unset.
func (a proxyAPI) kindFor(ctx context.Context, task domain.TaskID, token string, pushRules bool) (domain.ProxyKind, domain.Task, error) {
	kind, t, err := a.kind(ctx, task, token)
	if err == nil && !pushRules {
		t = t.WithoutPushRules()
	}
	return kind, t, err
}

func (a proxyAPI) Policy(ctx context.Context, task domain.TaskID, token string, says domain.ProxyUnderstands) (domain.Policy, error) {
	if domain.IsWarmBuild(task) {
		return a.buildPolicy(ctx, task, token)
	}
	if domain.IsHeldBox(task) {
		return a.heldPolicy(ctx, task, token)
	}
	kind, t, err := a.kindFor(ctx, task, token, says.PushRules)
	if err != nil {
		return domain.Policy{}, err
	}
	p, reads, err := taskPolicy(ctx, a.svc, a.reads, kind, a.portal, t)
	if err != nil {
		return domain.Policy{}, err
	}
	if kind == domain.BoxProxy {
		if p, err = a.boxPolicy(ctx, p, t); err != nil {
			return domain.Policy{}, err
		}
	}
	p.Ungranted.Spec, p.SpecVersion = t.SpecRef(), t.SpecVersion
	if p.OwnPulls, err = a.ownPulls(ctx, t); err != nil {
		return domain.Policy{}, err
	}
	p.DefaultBranch, err = a.defaultBranch(ctx, task, t.Repo)
	p.Pushes = a.pushTargets(ctx, t)
	p.DefaultPush = t.DefaultPushes()
	p.NoOwnPush = !t.PushesOwn()
	if kind == domain.BoxProxy && err == nil {
		p.APIGrants = a.apiGrants(ctx, t, reads)
	}
	return p.WithPreset(), err
}

// apiGrants are the repositories t's access over reads opens GitHub API paths on, bounded by the repositories Settings
// lists, which it asks GitHub for only when t may reach another repository. A list GitHub cannot give opens none, and
// the rest of the policy still serves; the proxy's next read asks again.
func (a proxyAPI) apiGrants(ctx context.Context, t domain.Task, reads domain.ReadSet) []domain.APIGrant {
	grants, err := t.APIGrants(reads, func() ([]domain.Repo, error) { return a.reads.listed(ctx) })
	if err != nil {
		a.log.Warn("no other repository's API opens: the App's installations could not be listed", "task", t.ID, "err", err)
	}
	return grants
}

// boxPolicy is p with what only a Box's proxy carries: the repository's own spec, the hosts t is granted, the requests
// a person allowed after they were blocked and, for a task a Try measures, that it is read only and the copies of its arm.
func (a proxyAPI) boxPolicy(ctx context.Context, p domain.Policy, t domain.Task) (domain.Policy, error) {
	p, err := a.withRepoSpec(ctx, p, t)
	if err != nil {
		return domain.Policy{}, err
	}
	if p, _, err = a.withTaskHosts(ctx, p, t); err != nil {
		return domain.Policy{}, err
	}
	p.ReadOnly, p.Copies = t.Measured(), t.Copies()
	return p, nil
}

// withTaskHosts is p with the hosts t's spec grants at the version it holds and the requests a person allowed after
// they were blocked, and t's blocked requests.
func (a proxyAPI) withTaskHosts(ctx context.Context, p domain.Policy, t domain.Task) (domain.Policy, []domain.BlockedRequest, error) {
	hosts, err := grantedHosts(ctx, a.db, t)
	if err != nil {
		return domain.Policy{}, nil, err
	}
	blocked, err := a.svc.BlockedRequests(ctx, t.ID)
	if err != nil {
		return domain.Policy{}, nil, err //nolint:wrapcheck // the service names the task
	}
	return p.WithTaskHosts(domain.WithSpecAllows(hosts, blocked)).WithTaskAllows(blocked), blocked, nil
}

// ownPulls are the pull requests moor's tasks opened on t's repository. A draft and a task a Try measured get none,
// since a Try's pull requests live on a shadow forge.
func (a proxyAPI) ownPulls(ctx context.Context, t domain.Task) ([]string, error) {
	if t.DraftOf != "" || t.Measured() {
		return nil, nil
	}
	return a.db.OpenedPulls(ctx, t.Repo) //nolint:wrapcheck // the store names the repository
}

// pushTargets are the repositories besides its own that t's grants give push on, each with its default branch.
func (a proxyAPI) pushTargets(ctx context.Context, t domain.Task) []domain.PushTarget {
	var out []domain.PushTarget
	for _, r := range t.PushRepos() {
		out = append(out, domain.PushTarget{Repo: r, DefaultBranch: a.branches.of(ctx, r)})
	}
	return out
}

// taskPolicy is the settings' policy for the proxy of kind of t, over its read set and the repositories it is granted,
// and that read set.
func taskPolicy(ctx context.Context, svc *settings.Service, rs *readSets, kind domain.ProxyKind, portal domain.Rule, t domain.Task) (domain.Policy, domain.ReadSet, error) {
	reads, err := rs.ofTask(ctx, t)
	if err != nil {
		return domain.Policy{}, domain.ReadSet{}, err
	}
	reads = reads.WithGrants(t.Repos)
	own, _ := t.KeyHolder()
	p, err := svc.Policy(ctx, kind, own, portal, reads, t.GrantedIn(reads))
	return p, reads, err //nolint:wrapcheck // the web branches on the service's own errors
}

// readableRepos gives the repositories of a task that its Box proxy fetches with its forge credentials and forge_clone
// checks out: of those it is granted and those its repository settings read. A submodule or pinned skill source is
// fetched by git alone and checked out by no forge_clone.
func readableRepos(svc *settings.Service, rs *readSets) func(context.Context, domain.Task) ([]domain.Repo, error) {
	return func(ctx context.Context, t domain.Task) ([]domain.Repo, error) {
		p, reads, err := taskPolicy(ctx, svc, rs, domain.BoxProxy, domain.Rule{}, t)
		if err != nil {
			return nil, err
		}
		candidates := reads.SpecReads()
		for _, r := range t.Repos {
			candidates = append(candidates, r.Repo)
		}
		var out []domain.Repo
		for _, r := range candidates {
			if p.FetchesWithCredentials(r) && !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
		return out, nil
	}
}

// withRepoSpec merges the newest spec of the task's repository into its Box policy, and notes on the task the version
// it merged when that changed. A note that fails to save is logged: the policy stands without it.
func (a proxyAPI) withRepoSpec(ctx context.Context, p domain.Policy, t domain.Task) (domain.Policy, error) {
	merged, v, err := a.specs.Merge(ctx, p, t.SettingsRepo())
	if err != nil {
		return domain.Policy{}, err //nolint:wrapcheck // the service names the repository
	}
	if v.N > 0 {
		used := "v" + strconv.Itoa(v.N) + " " + domain.TextSum(v.Text)
		if _, err := a.tasks.RepoSpecUsed(ctx, a.db, t.ID, used); err != nil {
			a.log.Warn("repo spec note", "task", t.ID, "err", err)
		}
	}
	return merged, nil
}

// defaultBranch is the task's repository's default branch, read from GitHub on the task's first policy read and
// kept on the task. A read that fails is kept as unknown, so the push guard refuses main and master instead.
func (a proxyAPI) defaultBranch(ctx context.Context, task domain.TaskID, repo domain.Repo) (string, error) {
	branch, read, err := a.db.DefaultBranch(ctx, task)
	if err != nil || read {
		return branch, err //nolint:wrapcheck // the store names the task
	}
	branch, err = a.hub.DefaultBranch(ctx, repo)
	if err != nil {
		a.log.Warn("default branch", "task", task, "err", err)
	}
	if err := a.db.SetDefaultBranch(ctx, task, branch); err != nil {
		return "", err //nolint:wrapcheck // the store names the task
	}
	branch, _, err = a.db.DefaultBranch(ctx, task)
	return branch, err //nolint:wrapcheck // the store names the task
}

func (a proxyAPI) Value(ctx context.Context, task domain.TaskID, token, credential, repository string, pushRules bool) (domain.CredentialValue, error) {
	if domain.IsWarmBuild(task) {
		w, err := a.build(ctx, task, token)
		if err != nil {
			return domain.CredentialValue{}, err
		}
		reads, err := a.reads.For(ctx, domain.RepoSettings(w.Repo), "")
		if err != nil {
			return domain.CredentialValue{}, err
		}
		return a.svc.BuildValue(ctx, reads, credential, repository) //nolint:wrapcheck // the web branches on the service's own errors
	}
	if domain.IsHeldBox(task) {
		if _, err := a.held(ctx, task, token); err != nil {
			return domain.CredentialValue{}, err
		}
		return domain.CredentialValue{}, fmt.Errorf("credential %q on a held Box's proxy: %w", credential, domain.ErrNotFound)
	}
	kind, t, err := a.kindFor(ctx, task, token, pushRules)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	reads, err := a.reads.ofTask(ctx, t)
	if err != nil {
		return domain.CredentialValue{}, err
	}
	reads = reads.WithGrants(t.Repos)
	if _, ok := domain.RepoSecretOf(credential); ok {
		return a.repoValue(ctx, kind, t, reads, credential)
	}
	own, _ := t.KeyHolder()
	scope := func(r domain.Repo) domain.ForgeScope { return t.ForgeScope(r, reads) }
	v, err := a.svc.Value(ctx, kind, reads, settings.Asker{Scope: scope, Own: own}, credential, repository)
	if err != nil {
		return v, err //nolint:wrapcheck // the web branches on the service's own errors
	}
	a.lacks.say(v.Lack)
	return v, nil
}

// repoValue is the value of a repo spec secret, which only the Box egress proxy of a task on that repository adds.
func (a proxyAPI) repoValue(ctx context.Context, kind domain.ProxyKind, t domain.Task, reads domain.ReadSet, credential string) (domain.CredentialValue, error) {
	if kind != domain.BoxProxy {
		return domain.CredentialValue{}, fmt.Errorf("credential %q on the %s proxy: %w", credential, kind, domain.ErrNotFound)
	}
	org, err := a.svc.Policy(ctx, kind, "", a.portal, reads, t.GrantedIn(reads))
	if err != nil {
		return domain.CredentialValue{}, err //nolint:wrapcheck // the web branches on the service's own errors
	}
	return a.specs.Value(ctx, org, t.SettingsRepo(), credential) //nolint:wrapcheck // the web branches on the service's own errors
}

// Blocked records a request a task's proxy refused. A warm build has no Run page to show one, so its refusals are
// only logged, and the build's own failure names what setup could not reach.
func (a proxyAPI) Blocked(ctx context.Context, task domain.TaskID, token string, h domain.BlockedHit) error {
	if domain.IsWarmBuild(task) {
		w, err := a.build(ctx, task, token)
		if err == nil {
			a.log.Info("warm build request refused", "repo", w.Repo, "machine", w.Machine, "host", h.Host, "method", h.Method, "path", h.Path, "reason", h.Reason)
		}
		return err
	}
	if domain.IsHeldBox(task) {
		b, err := a.held(ctx, task, token)
		if err == nil {
			a.log.Info("held Box request refused", "box", task, "owner", b.Owner, "machine", b.Host, "host", h.Host, "method", h.Method, "path", h.Path, "reason", h.Reason)
		}
		return err
	}
	kind, _, err := a.kind(ctx, task, token)
	if err != nil {
		return err
	}
	h.Task, h.Proxy = task, kind
	return a.svc.RecordBlocked(ctx, h) //nolint:wrapcheck // the web branches on the service's own errors
}

// Output records a write of the task that its forge accepted. A warm build produces nothing a person reads, so its
// writes are only logged.
func (a proxyAPI) Output(ctx context.Context, id domain.TaskID, token string, d domain.OutputData) error {
	if domain.IsWarmBuild(id) {
		w, err := a.build(ctx, id, token)
		if err == nil {
			a.log.Info("warm build wrote to the forge", "repo", w.Repo, "kind", d.Kind, "url", d.URL)
		}
		return err
	}
	if domain.IsHeldBox(id) {
		_, err := a.held(ctx, id, token)
		if err == nil {
			a.log.Info("held Box wrote to the forge", "box", id, "kind", d.Kind, "url", d.URL)
		}
		return err
	}
	if _, _, err := a.kind(ctx, id, token); err != nil {
		return err
	}
	_, err := a.tasks.RecordOutput(ctx, id, d)
	return err //nolint:wrapcheck // the web branches on the service's own errors
}

// ModelLimit notes a usage limit of the task's model host, which only its desk proxy sees, or that the limit ended.
func (a proxyAPI) ModelLimit(ctx context.Context, id domain.TaskID, token string, l task.Limit) error {
	if domain.IsWarmBuild(id) || domain.IsHeldBox(id) {
		return domain.ErrBadToken
	}
	kind, _, err := a.kind(ctx, id, token)
	if err != nil {
		return err
	}
	if kind != domain.DeskProxy {
		return fmt.Errorf("a %s token reports no model limit: %w", kind, domain.ErrBadToken)
	}
	_, err = a.tasks.ModelLimit(ctx, a.db, id, l)
	return err //nolint:wrapcheck // the web branches on the service's own errors
}

// ruleEnv reads the variables the newest settings set for a task from each rule the proxy of kind enforces, a
// placeholder as its fake token and {repo} as the task's repository. The Box egress proxy's rules, with those of the
// task's settings repository's spec when specs is given, set the Box's, and the model rules, which only the desk proxy
// enforces, set the harness session's. A failed read sets none. The repository it is given is unused: the task's stored
// fact decides.
func ruleEnv(svc *settings.Service, specs *repospec.Service, _ domain.Repo, kind domain.ProxyKind, log *slog.Logger) func(context.Context, domain.Task) []wire.EnvVar {
	return func(ctx context.Context, t domain.Task) []wire.EnvVar {
		reads := domain.NewReadSet(t.Repo, nil, nil)
		p, err := svc.Policy(ctx, kind, "", domain.Rule{}, reads, t.GrantedIn(reads))
		if err == nil && specs != nil {
			p, _, err = specs.Merge(ctx, p, t.SettingsRepo())
		}
		if err != nil {
			log.Warn("rule env", "proxy", kind, "task", t.ID, "err", err)
			return nil
		}
		env := p.Env(t.Repo)
		out := make([]wire.EnvVar, len(env))
		for i, v := range env {
			out[i] = wire.EnvVar{Name: v.Name, Value: v.Value}
		}
		return out
	}
}
