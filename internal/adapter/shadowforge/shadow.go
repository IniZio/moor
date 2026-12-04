package shadowforge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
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
}

// Open copies the repository and gives the shadow over the copy.
func Open(ctx context.Context, s Seed) (*Shadow, error) {
	api, err := url.Parse(s.API)
	if err != nil {
		return nil, fmt.Errorf("the API of the shadow of %s: %w", s.Repo, err)
	}
	tok, err := s.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("a read token for the shadow of %s: %w", s.Repo, err)
	}
	g, err := SeedGit(ctx, s.Dir, strings.TrimSuffix(s.Git, "/")+"/"+s.Repo+".git", tok)
	if err != nil {
		return nil, err
	}
	return &Shadow{git: g, forge: NewForge(s.Repo, g, s.Page, upstream(api, s.Token))}, nil
}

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
			pr.Out.Header.Set("Authorization", "token "+tok)
		}}).ServeHTTP(w, r)
	})
}
