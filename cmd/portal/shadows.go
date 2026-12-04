package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/shadowforge"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
)

// shadowKeep is how long a replica keeps a measured task's shadow forge after its proxy's last call, so the Try page
// shows what the task made. A restart of the replica drops every shadow sooner.
const shadowKeep = 7 * 24 * time.Hour

// seedLimit bounds the clone that seeds a shadow.
const seedLimit = 10 * time.Minute

// shadows keeps the shadow forge of each task a Try measures, in this replica's memory and a temporary folder: a
// copy of the task's repository cloned with a read token at its proxy's first call, and GitHub's API over it. Each
// task has its own, so the arms of a Try never push over each other's branches.
type shadows struct {
	svc    *settings.Service
	hub    *githubApp
	git    string // where the forge serves git, such as https://github.com
	public string
	mu     sync.Mutex
	open   map[domain.TaskID]*shadow
}

type shadow struct {
	ready chan struct{}
	err   error
	used  time.Time
	dir   string
	git   *shadowforge.Git
	forge *shadowforge.Forge
}

func newShadows(git, public string, svc *settings.Service, hub *githubApp) *shadows {
	return &shadows{svc: svc, hub: hub, git: strings.TrimSuffix(git, "/"), public: public, open: map[domain.TaskID]*shadow{}}
}

// Shadow is the shadow forge of the measured task whose Box egress proxy holds token.
func (a proxyAPI) Shadow(ctx context.Context, id domain.TaskID, token string) (http.Handler, error) {
	kind, t, err := a.kind(ctx, id, token)
	if err != nil {
		return nil, err
	}
	if kind != domain.BoxProxy || !t.Measured() {
		return nil, fmt.Errorf("the %s proxy of task %s has no shadow forge: %w", kind, id, domain.ErrBadToken)
	}
	return a.shadows.of(ctx, t)
}

// ShadowMade is what the task made on its shadow, nothing when this replica holds no shadow of it.
func (a proxyAPI) ShadowMade(ctx context.Context, id domain.TaskID) (domain.ShadowMade, error) {
	sh, ok := a.shadows.held(id)
	if !ok {
		return domain.ShadowMade{}, nil
	}
	branches, err := sh.git.Branches(ctx)
	made := domain.ShadowMade{Branches: make([]domain.ShadowBranch, len(branches))}
	for i, b := range branches {
		made.Branches[i] = domain.ShadowBranch(b)
	}
	for _, p := range sh.forge.Pulls() {
		made.Pulls = append(made.Pulls, domain.ShadowPull(p))
	}
	return made, err //nolint:wrapcheck // the shadow names the git call
}

// ShadowPull is pull request n of the task's shadow and its diff.
func (a proxyAPI) ShadowPull(ctx context.Context, id domain.TaskID, n int) (domain.ShadowPull, string, error) {
	sh, ok := a.shadows.held(id)
	if !ok {
		return domain.ShadowPull{}, "", domain.ErrNotFound
	}
	for _, p := range sh.forge.Pulls() {
		if p.Number == n {
			diff, _, err := sh.forge.Diff(ctx, n)
			return domain.ShadowPull(p), diff, err
		}
	}
	return domain.ShadowPull{}, "", domain.ErrNotFound
}

// of is the task's shadow, seeded on its first call. A seed that fails is dropped, so the next call seeds again.
func (s *shadows) of(ctx context.Context, t domain.Task) (*shadow, error) {
	now := time.Now()
	s.mu.Lock()
	s.sweep(now)
	sh, ok := s.open[t.ID]
	if !ok {
		sh = &shadow{ready: make(chan struct{})}
		s.open[t.ID] = sh
	}
	sh.used = now
	s.mu.Unlock()
	if !ok {
		sh.err = s.seed(ctx, t, sh)
		if sh.err != nil {
			s.mu.Lock()
			delete(s.open, t.ID)
			s.mu.Unlock()
		}
		close(sh.ready)
	}
	select {
	case <-sh.ready:
		return sh, sh.err
	case <-ctx.Done():
		return nil, fmt.Errorf("the shadow of task %s: %w", t.ID, ctx.Err())
	}
}

// sweep drops the shadows no call used for shadowKeep.
func (s *shadows) sweep(now time.Time) {
	for id, sh := range s.open {
		select {
		case <-sh.ready:
		default:
			continue
		}
		if now.Sub(sh.used) > shadowKeep {
			delete(s.open, id)
			_ = os.RemoveAll(sh.dir)
		}
	}
}

func (s *shadows) seed(ctx context.Context, t domain.Task, sh *shadow) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), seedLimit)
	defer cancel()
	keys, err := s.svc.GitHubApp(ctx)
	if err != nil {
		return fmt.Errorf("the shadow of task %s: %w", t.ID, err)
	}
	up := &upstream{mint: func(ctx context.Context) (domain.CredentialValue, error) { return s.hub.MintRead(ctx, keys, t.Repo) }}
	if up.base, err = url.Parse(keys.API()); err != nil {
		return fmt.Errorf("the API of the shadow of task %s: %w", t.ID, err)
	}
	tok, err := up.token(ctx)
	if err != nil {
		return err
	}
	if sh.dir, err = os.MkdirTemp("", "moor-shadow-"+string(t.ID)+"-"); err != nil {
		return fmt.Errorf("the shadow of task %s: %w", t.ID, err)
	}
	if sh.git, err = shadowforge.SeedGit(ctx, sh.dir, s.git+"/"+string(t.Repo.Path)+".git", tok); err != nil {
		return err //nolint:wrapcheck // the shadow names the repository
	}
	sh.forge = shadowforge.NewForge(string(t.Repo.Path), sh.git, s.public+"/tasks/"+string(t.ID)+"/shadow", up)
	return nil
}

// ServeHTTP answers a call the proxy sent on, whose path is the forge's host and then its own path.
func (sh *shadow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = "/"+rest, ""
	switch host {
	case "github.com":
		sh.git.ServeHTTP(w, r)
	case "api.github.com":
		sh.forge.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// held is the task's seeded shadow.
func (s *shadows) held(id domain.TaskID) (*shadow, bool) {
	s.mu.Lock()
	sh, ok := s.open[id]
	s.mu.Unlock()
	if !ok {
		return nil, false
	}
	select {
	case <-sh.ready:
		return sh, sh.err == nil
	default:
		return nil, false
	}
}

// upstream is the real API behind a read token, minted again a minute before it expires.
type upstream struct {
	base *url.URL
	mint func(context.Context) (domain.CredentialValue, error)
	mu   sync.Mutex
	tok  domain.CredentialValue
}

func (u *upstream) token(ctx context.Context) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.tok.Value == "" || (!u.tok.Expires.IsZero() && time.Until(u.tok.Expires) < time.Minute) {
		v, err := u.mint(ctx)
		if err != nil {
			return "", fmt.Errorf("a read token for the shadow: %w", err)
		}
		u.tok = v
	}
	return u.tok.Value, nil
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tok, err := u.token(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(u.base)
		pr.Out.Header.Set("Authorization", "token "+tok)
	}}).ServeHTTP(w, r)
}
