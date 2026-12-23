package shadowforge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/IniZio/moor/internal/domain"
)

// saveTries is how often a write applies and saves before the shadow gives up on a store that keeps moving.
const saveTries = 3

// Shadow is one measured task's shadow forge: its copy of the task's repository and GitHub's API over the copy. It
// serves both at /{host}/{GitHub's own path}, github.com for git and api.github.com for the API. It keeps its copy
// equal to the arm's stored copy: it loads a newer version before it answers a request, and saves before it answers
// a new pull request, comment or review.
type Shadow struct {
	git   *Git
	forge *Forge
	store Store

	// mu is held to read the copy, and alone to load into it or write it.
	mu sync.RWMutex
	// version is the stored version the copy holds, 0 when it must load the whole stored copy again.
	version int64
	// seed is the arm's picture of the repository, nil for a stored copy that has none, which the copy's own
	// picture then stands in for.
	seed *domain.CopySeed
}

// Store is the stored copy of one repository of an arm run, which every proxy of the arm loads and saves to.
type Store interface {
	// Load is the stored copy, and true when its version is above after. A copy nobody saved has version 0.
	Load(ctx context.Context, after int64) (saved domain.CopySaved, newer bool, err error)
	// Save stores c as the next version when the stored version is read, and gives that version. It gives
	// domain.ErrCopyMoved when the stored version is not read.
	Save(ctx context.Context, read int64, c domain.CopySaved) (version int64, err error)
}

// Seed says where a shadow copies its repository from, where its pull requests show, and how it reads GitHub.
type Seed struct {
	// Dir is the folder the copy goes in, and Repo the repository as owner/name.
	Dir, Repo string
	// Git and API are GitHub's git and API bases, such as https://github.com and https://api.github.com.
	Git, API string
	// Page is the page that shows the shadow's pull requests.
	Page string
	// Token is a read token, asked for at the seed and for each read the shadow hands to the real API.
	Token func(context.Context) (string, error)
	// Store is the arm's stored copy of the repository, which the shadow loads and saves to.
	Store Store
	// Saved is what a proxy that saves through the old route kept of an earlier shadow, which this one starts from
	// when Store is nil.
	Saved domain.ShadowSaved
	// Ref is a ref the Try pinned, which the arm's copy starts at Commit.
	Ref, Commit string
	// MaxBundle is the most the Try's pushed objects may take, MaxBundle when zero.
	MaxBundle int64
}

// Open clones the repository and sets the clone to the arm's stored copy. With no stored copy yet, it saves its own
// picture as the arm's seed, or loads the copy of a proxy that saved first.
func Open(ctx context.Context, s Seed) (*Shadow, error) {
	api, err := url.Parse(s.API)
	if err != nil {
		return nil, fmt.Errorf("the API of the shadow of %s: %w", s.Repo, err)
	}
	if s.MaxBundle == 0 {
		s.MaxBundle = MaxBundle
	}
	g, err := seedGit(ctx, s.Dir, strings.TrimSuffix(s.Git, "/")+"/"+s.Repo+".git", s.Token, s.MaxBundle)
	if err != nil {
		return nil, err
	}
	if s.Ref != "" {
		if err := g.pin(ctx, s.Ref, s.Commit); err != nil {
			return nil, err
		}
	}
	sh := &Shadow{git: g, forge: NewForge(s.Repo, g, s.Page, upstream(api, s.Token)), store: s.Store}
	if sh.store == nil {
		sh.store = keptFrom(s.Saved)
	}
	if err := sh.open(ctx); err != nil {
		return nil, err
	}
	return sh, nil
}

// open sets the fresh clone to the stored copy, or saves its picture as the arm's seed when there is none.
func (sh *Shadow) open(ctx context.Context) error {
	saved, _, err := sh.store.Load(ctx, 0)
	if err != nil {
		return fmt.Errorf("load the Try's copy of %s: %w", sh.forge.repo, err)
	}
	if saved.Version == 0 {
		if won, err := sh.first(ctx); won || err != nil {
			return err
		}
		if saved, _, err = sh.store.Load(ctx, 0); err != nil {
			return fmt.Errorf("load the Try's copy of %s: %w", sh.forge.repo, err)
		}
	}
	return sh.replace(ctx, saved)
}

// first saves the copy's own picture as the arm's seed, and is false when another proxy saved one first.
func (sh *Shadow) first(ctx context.Context) (bool, error) {
	seed := &domain.CopySeed{Refs: map[string]domain.Commit{}, Newest: sh.forge.highest(ctx)}
	for ref, sha := range sh.git.seeded {
		seed.Refs[ref] = domain.Commit(sha)
	}
	v, err := sh.store.Save(ctx, 0, domain.CopySaved{Seeded: seed})
	if errors.Is(err, domain.ErrCopyMoved) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("save the Try's copy of %s: %w", sh.forge.repo, err)
	}
	sh.seed, sh.version = seed, v
	sh.forge.replace(nil, seed.Newest, true)
	return true, nil
}

// replace makes the copy the stored one: its refs, pull requests, comments and reviews. Nothing the copy made and
// did not save survives.
func (sh *Shadow) replace(ctx context.Context, saved domain.CopySaved) error {
	sh.version = 0
	if saved.Seeded != nil {
		sh.seed = saved.Seeded
	}
	seeded := sh.git.seeded
	if sh.seed != nil {
		seeded = map[string]string{}
		for ref, sha := range sh.seed.Refs {
			seeded[ref] = string(sha)
		}
	}
	refs, wrote := maps.Clone(seeded), map[string]bool{}
	for _, b := range saved.Made.Branches {
		refs["refs/heads/"+b.Name], wrote["refs/heads/"+b.Name] = b.SHA, true
	}
	for _, p := range saved.Made.Pulls {
		refs["refs/pull/"+strconv.Itoa(p.Number)+"/head"] = p.SHA
	}
	if err := sh.git.replace(ctx, saved.Bundle, seeded, refs, wrote); err != nil {
		return err
	}
	if sh.seed != nil {
		sh.forge.replace(saved.Made.Pulls, sh.seed.Newest, true)
	} else {
		sh.forge.replace(saved.Made.Pulls, 0, false)
	}
	sh.version = saved.Version
	return nil
}

// sync loads the stored copy when it is newer than the one the copy holds. mu is held alone.
func (sh *Shadow) sync(ctx context.Context) error {
	saved, newer, err := sh.store.Load(ctx, sh.version)
	if err != nil {
		return fmt.Errorf("load the Try's copy of %s: %w", sh.forge.repo, err)
	}
	if !newer {
		return nil
	}
	return sh.replace(ctx, saved)
}

// save stores what the arm made on the copy as the version after the one it holds. mu is held alone.
func (sh *Shadow) save(ctx context.Context) error {
	made, err := sh.made(ctx)
	if err != nil {
		return err
	}
	bundle, err := sh.git.Bundle(ctx)
	if err != nil {
		return err
	}
	v, err := sh.store.Save(ctx, sh.version, domain.CopySaved{Made: made, Bundle: bundle})
	if err != nil {
		return fmt.Errorf("save the Try's copy of %s: %w", sh.forge.repo, err)
	}
	sh.version = v
	sh.git.wrote = map[string]bool{}
	for _, b := range made.Branches {
		sh.git.wrote["refs/heads/"+b.Name] = true
	}
	return nil
}

// reset sets the copy back to the stored one after a write it could not save. When that load fails too, the next
// request loads the whole stored copy before it answers.
func (sh *Shadow) reset(ctx context.Context) {
	sh.version = 0
	_ = sh.sync(ctx)
}

// Bundle is a git bundle of the objects the Try pushed that the forge lacks, none when it pushed none.
func (sh *Shadow) Bundle(ctx context.Context) ([]byte, error) {
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	return sh.git.Bundle(ctx)
}

// ServeHTTP answers a call whose path is the forge's host and then its own path, from the newest stored copy.
func (sh *Shadow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = "/"+rest, ""
	var h http.Handler
	switch host {
	case "github.com":
		h = sh.git
	case "api.github.com":
		h = sh.forge
	default:
		http.NotFound(w, r)
		return
	}
	push := host == "github.com" && strings.HasSuffix(r.URL.Path, "/git-receive-pack")
	write := push || host == "api.github.com" && r.Method != http.MethodGet && r.Method != http.MethodHead
	sh.mu.Lock()
	if err := sh.sync(r.Context()); err != nil {
		sh.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if !write {
		sh.mu.Unlock()
		sh.mu.RLock()
		defer sh.mu.RUnlock()
		h.ServeHTTP(w, r)
		return
	}
	defer sh.mu.Unlock()
	if push {
		sh.push(w, r)
		return
	}
	sh.write(w, r)
}

// push lets git take a push and then saves it. A push that moved no ref saves nothing; one whose save fails is
// set back to the stored copy, though git has answered it.
func (sh *Shadow) push(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	before, err := sh.git.refs(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	sh.git.ServeHTTP(w, r)
	after, err := sh.git.refs(ctx)
	if err == nil && maps.Equal(before, after) {
		return
	}
	if err != nil || sh.save(ctx) != nil {
		sh.reset(ctx)
	}
}

// write applies an API call and saves what it kept before it answers. A call the copy could not keep is set back,
// and answered 503.
func (sh *Shadow) write(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rec, err := sh.keep(r, body)
	if err != nil {
		sh.reset(r.Context())
		http.Error(w, "the Try's copy could not keep this call, and holds nothing of it: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	send(w, rec)
}

// keep applies an API call and saves what it kept. When the save loses it loads the newer copy and applies the call
// again, saveTries times in all.
func (sh *Shadow) keep(r *http.Request, body []byte) (*httptest.ResponseRecorder, error) {
	for try := 1; ; try++ {
		rec, kept := sh.apply(r, body)
		if !kept {
			return rec, nil
		}
		err := sh.save(r.Context())
		if err == nil {
			return rec, nil
		}
		if try == saveTries || !errors.Is(err, domain.ErrCopyMoved) {
			return nil, err
		}
		if err := sh.sync(r.Context()); err != nil {
			return nil, err
		}
	}
}

// apply answers the API call r with body into a recorder, and is true when the forge kept something of it.
func (sh *Shadow) apply(r *http.Request, body []byte) (*httptest.ResponseRecorder, bool) {
	edits := sh.forge.edited()
	rec := httptest.NewRecorder()
	q := r.Clone(r.Context())
	q.Body = io.NopCloser(bytes.NewReader(body))
	sh.forge.ServeHTTP(rec, q)
	return rec, sh.forge.edited() != edits
}

func send(w http.ResponseWriter, rec *httptest.ResponseRecorder) {
	maps.Copy(w.Header(), rec.Header())
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// kept is a stored copy the shadow keeps itself, for a proxy that saves through the old route: it starts from what
// that route kept, as a stored copy with no seed.
type kept struct {
	mu sync.Mutex
	c  domain.CopySaved
}

func keptFrom(saved domain.ShadowSaved) *kept {
	k := &kept{}
	if !saved.Made.Empty() {
		k.c = domain.CopySaved{Version: 1, Made: saved.Made, Bundle: saved.Bundle}
	}
	return k
}

func (k *kept) Load(_ context.Context, after int64) (domain.CopySaved, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.c, k.c.Version > after, nil
}

func (k *kept) Save(_ context.Context, read int64, c domain.CopySaved) (int64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.c.Version != read {
		return 0, &domain.CopyMovedError{Stored: k.c.Version}
	}
	c.Version = read + 1
	k.c = c
	return c.Version, nil
}

// upstream is the real API at base behind a read token.
func upstream(base *url.URL, token func(context.Context) (string, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, err := token(r.Context())
		if err != nil {
			http.Error(w, "a read token for the shadow: "+err.Error(), http.StatusBadGateway)
			return
		}
		(&httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(base)
			pr.Out.Header.Del("Authorization")
			if tok != "" {
				pr.Out.Header.Set("Authorization", "token "+tok)
			}
		}}).ServeHTTP(w, r)
	})
}
