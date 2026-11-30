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
	"github.com/IniZio/moor/internal/domain"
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
	// owner is the person key the names a sign-in proxy gave are moved to at cutover.
	owner domain.Person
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
	fs.Func("owner-person", "with github sign-in, the owner's person key, such as github.com/1234567, that the people a sign-in proxy named move to (PORTAL_OWNER_PERSON)", func(s string) error {
		c.owner = domain.Person(s)
		return nil
	})
	c.owner = domain.Person(getenv("PORTAL_OWNER_PERSON"))
}

func (c *signInConfig) own() bool { return c.mode == signInGitHub }

func (c *signInConfig) check() error {
	switch c.mode {
	case signInHeader:
		return nil
	case signInGitHub:
		if c.owner != "" && c.owner.Kind() != domain.PersonForge {
			return errors.New("owner-person must be a person key, <forge host>/<user id>")
		}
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

// cutoverPeople moves the people a sign-in proxy named to person keys, as own sign-in needs: agent to the agent
// service and any other name to the owner. It runs at each start and changes nothing once every value has moved.
func cutoverPeople(ctx context.Context, db *store.Store, owner domain.Person) error {
	counts, err := db.RewritePeople(ctx, func(p domain.Person) (domain.Person, error) {
		next := p.Cutover(owner)
		if next == "" && p != "" {
			return "", errors.New("sign-in: stored people need the owner's person key to move to; set PORTAL_OWNER_PERSON")
		}
		return next, nil
	})
	if err != nil {
		return fmt.Errorf("move people to person keys: %w", err)
	}
	slog.Info("sign-in: people moved to person keys", "rows", counts)
	return nil
}

// webPeople names the people who signed in here, and no one without own sign-in.
func webPeople(s *signin.Service, db *store.Store) web.People {
	if s == nil {
		return nil
	}
	return db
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
