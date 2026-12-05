package shadowforge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// Shadow is one measured task's shadow forge: its copy of the task's repository and GitHub's API over the copy. It
// serves both at /{host}/{GitHub's own path}, github.com for git and api.github.com for the API.
type Shadow struct {
	git   *Git
	forge *Forge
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
	// Saved is what the shadow's proxy saved of an earlier shadow of the same Try, which this one starts from.
	Saved domain.ShadowSaved
	// MaxBundle is the most the Try's pushed objects may take, MaxBundle when zero.
	MaxBundle int64
}

// Open copies the repository, adds what the Try made on an earlier shadow, and gives the shadow over the copy.
func Open(ctx context.Context, s Seed) (*Shadow, error) {
	api, err := url.Parse(s.API)
	if err != nil {
		return nil, fmt.Errorf("the API of the shadow of %s: %w", s.Repo, err)
	}
	tok, err := s.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("a read token for the shadow of %s: %w", s.Repo, err)
	}
	if s.MaxBundle == 0 {
		s.MaxBundle = MaxBundle
	}
	g, err := seedGit(ctx, s.Dir, strings.TrimSuffix(s.Git, "/")+"/"+s.Repo+".git", tok, s.MaxBundle)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, b := range s.Saved.Made.Branches {
		refs["refs/heads/"+b.Name] = b.SHA
	}
	for _, p := range s.Saved.Made.Pulls {
		refs["refs/pull/"+strconv.Itoa(p.Number)+"/head"] = p.SHA
	}
	if err := g.restore(ctx, s.Saved.Bundle, refs); err != nil {
		return nil, err
	}
	f := NewForge(s.Repo, g, s.Page, upstream(api, s.Token))
	f.restore(s.Saved.Made.Pulls)
	return &Shadow{git: g, forge: f}, nil
}

// Bundle is a git bundle of the objects the Try pushed that the forge lacks, none when it pushed none.
func (sh *Shadow) Bundle(ctx context.Context) ([]byte, error) { return sh.git.Bundle(ctx) }

// ServeHTTP answers a call whose path is the forge's host and then its own path.
func (sh *Shadow) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
