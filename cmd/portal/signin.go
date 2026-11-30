package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/signin"
	"github.com/IniZio/moor/internal/web"
)

// signInConfig is how people sign in: through the header a sign-in proxy sets, or through the GitHub App's user
// authorization, whose client id and secret come from the environment only.
type signInConfig struct {
	mode     string
	github   github.IdentityConfig
	identity *github.Identity
	// clock ages sessions and tokens, the wall clock when nil; sweepEvery spaces the sweeps, hourly when zero.
	clock      func() time.Time
	sweepEvery time.Duration
}

const (
	signInHeader = "header"
	signInGitHub = "github"
)

func (c *signInConfig) bind(fs *flag.FlagSet, getenv func(string) string) {
	fs.StringVar(&c.mode, "sign-in", orDefault(getenv("PORTAL_SIGN_IN"), signInHeader), "how people sign in: header, the person a sign-in proxy names in -user-header, or github, the portal's own sign-in with PORTAL_GITHUB_CLIENT_ID and PORTAL_GITHUB_CLIENT_SECRET (PORTAL_SIGN_IN)")
	fs.StringVar(&c.github.WebURL, "github-url", orDefault(getenv("PORTAL_GITHUB_URL"), "https://github.com"), "the GitHub people sign in on (PORTAL_GITHUB_URL)")
	fs.StringVar(&c.github.APIBase, "github-api-url", orDefault(getenv("PORTAL_GITHUB_API_URL"), "https://api.github.com"), "that GitHub's API (PORTAL_GITHUB_API_URL)")
	c.github.ClientID, c.github.ClientSecret = getenv("PORTAL_GITHUB_CLIENT_ID"), getenv("PORTAL_GITHUB_CLIENT_SECRET")
}

func (c *signInConfig) own() bool { return c.mode == signInGitHub }

func (c *signInConfig) check() error {
	switch c.mode {
	case signInHeader:
		return nil
	case signInGitHub:
		id, err := github.NewIdentity(c.github)
		if err != nil {
			return fmt.Errorf("sign-in github: %w", err)
		}
		c.identity = id
		return nil
	}
	return errors.New("sign-in must be header or github")
}

// checkRequired checks the sign-in and that nothing the portal cannot start without is missing.
func (c *config) checkRequired() error {
	if err := c.signIn.check(); err != nil {
		return err
	}
	for name, val := range c.required() {
		if val == "" {
			return fmt.Errorf("%s is required, as a flag or its environment variable", name)
		}
	}
	return nil
}

// required names what the portal cannot start without. The user header is one only while it names the person.
func (c *config) required() map[string]string {
	out := map[string]string{"database-url": c.database}
	if !c.signIn.own() {
		out["user-header"] = c.userHeader
	}
	return out
}

// newSignIn is the portal's own sign-in, or nil when the header names the person.
func newSignIn(cfg config, db *store.Store, box *secretbox.Box) *signin.Service {
	if !cfg.signIn.own() || cfg.signIn.identity == nil {
		return nil
	}
	clock := cfg.signIn.clock
	if clock == nil {
		clock = systemClock{}.Now
	}
	return signin.New(cfg.signIn.identity, db, box, clock)
}

// webSignIn hands the web handler the sign-in, and no sign-in at all, never a nil service, without one.
func webSignIn(s *signin.Service) web.SignIn {
	if s == nil {
		return nil
	}
	return s
}

// sweepSignIns sweeps ended sessions at once and then every interval, until ctx ends.
func sweepSignIns(ctx context.Context, s *signin.Service, every time.Duration) {
	if every <= 0 {
		every = time.Hour
	}
	for wait := time.Duration(0); (wallClock{}).Wait(ctx, wait); wait = every {
		if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("sign-in: sweep ended sessions", "err", err)
		}
	}
}
