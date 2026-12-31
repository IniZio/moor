package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/github"
	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/signin"
	"github.com/IniZio/moor/internal/web"
)

// signInConfig is how people sign in: through the header a sign-in proxy sets, through the GitHub App's user
// authorization, or through an OpenID provider. Client secrets come from the environment only.
type signInConfig struct {
	mode     string
	github   github.IdentityConfig
	identity *github.Identity
	oidc     signin.OIDCConfig
	// clock ages sessions and tokens, the wall clock when nil; sweepEvery spaces the sweeps, hourly when zero.
	clock      func() time.Time
	sweepEvery time.Duration
	// owner is the person key the names a sign-in proxy gave are moved to at cutover.
	owner domain.Person
}

const (
	signInHeader = "header"
	signInGitHub = "github"
	signInOIDC   = "oidc"
)

func (c *signInConfig) bind(fs *flag.FlagSet, getenv func(string) string) {
	fs.StringVar(&c.mode, "sign-in", orDefault(getenv("PORTAL_SIGN_IN"), signInHeader), "how people sign in: header, the person a sign-in proxy names in -user-header; github, the portal's own sign-in with PORTAL_GITHUB_CLIENT_ID and PORTAL_GITHUB_CLIENT_SECRET; or oidc, the portal's own sign-in through -oidc-issuer, the person being their email (PORTAL_SIGN_IN)")
	fs.StringVar(&c.oidc.Issuer, "oidc-issuer", getenv("PORTAL_OIDC_ISSUER"), "with oidc sign-in, the OpenID provider's issuer, such as https://example.authgear.cloud (PORTAL_OIDC_ISSUER)")
	fs.StringVar(&c.oidc.ClientID, "oidc-client-id", getenv("PORTAL_OIDC_CLIENT_ID"), "with oidc sign-in, the portal's client id at the provider (PORTAL_OIDC_CLIENT_ID); PORTAL_OIDC_CLIENT_SECRET, environment only, is empty for a public client")
	c.oidc.ClientSecret = getenv("PORTAL_OIDC_CLIENT_SECRET")
	fs.StringVar(&c.github.WebURL, "github-url", orDefault(getenv("PORTAL_GITHUB_URL"), "https://github.com"), "the GitHub people sign in on (PORTAL_GITHUB_URL)")
	fs.StringVar(&c.github.APIBase, "github-api-url", orDefault(getenv("PORTAL_GITHUB_API_URL"), "https://api.github.com"), "that GitHub's API (PORTAL_GITHUB_API_URL)")
	c.github.ClientID, c.github.ClientSecret = getenv("PORTAL_GITHUB_CLIENT_ID"), getenv("PORTAL_GITHUB_CLIENT_SECRET")
	fs.Func("owner-person", "with github sign-in, the owner's person key, such as github.com/1234567, that the people a sign-in proxy named move to (PORTAL_OWNER_PERSON)", func(s string) error {
		c.owner = domain.Person(s)
		return nil
	})
	c.owner = domain.Person(getenv("PORTAL_OWNER_PERSON"))
}

// own tells whether the portal signs people in itself, and so reads no identity header.
func (c *signInConfig) own() bool { return c.mode != signInHeader }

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
	case signInOIDC:
		if c.oidc.Issuer == "" || c.oidc.ClientID == "" {
			return errors.New("sign-in oidc needs oidc-issuer and oidc-client-id")
		}
		return nil
	}
	return errors.New("sign-in must be header, github or oidc")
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
	if c.signIn.mode == signInOIDC {
		out["public-url"] = c.publicURL
	}
	return out
}

func (c *signInConfig) now() func() time.Time {
	if c.clock == nil {
		return systemClock{}.Now
	}
	return c.clock
}

// newSignIn is the portal's own sign-in through GitHub, or nil with any other.
func newSignIn(cfg config, db *store.Store, box *secretbox.Box) *signin.Service {
	if cfg.signIn.mode != signInGitHub || cfg.signIn.identity == nil {
		return nil
	}
	return signin.New(cfg.signIn.identity, db, box, cfg.signIn.now())
}

// webSignIn hands the web handler the sign-in, and no sign-in at all, never a nil service, without one.
func webSignIn(cfg config, gh *signin.Service, db *store.Store, box *secretbox.Box) web.SignIn {
	switch {
	case gh != nil:
		return forgeSignIn{gh}
	case cfg.signIn.mode == signInOIDC:
		oc := cfg.signIn.oidc
		oc.RedirectURL = strings.TrimSuffix(cfg.publicURL, "/") + web.OIDCCallbackPath
		oc.Resource = web.MCPResource(cfg.publicURL)
		o := signin.NewOIDC(oc, box, db, cfg.signIn.now())
		return oidcSignIn{o, signin.NewApprovals(db, strings.TrimSuffix(cfg.publicURL, "/")+"/signin/device", cfg.signIn.now(), o.ApprovedSessionFor)}
	}
	return nil
}

// webSights hands the notifier what each person sees with GitHub sign-in, and nothing, so every push goes out, without.
func webSights(gh *signin.Service) web.Sights {
	if gh == nil {
		return nil
	}
	return storedSights{gh}
}

type storedSights struct{ *signin.Service }

func (s storedSights) SightOf(ctx context.Context, p domain.Person) (domain.Sight, error) {
	return s.StoredSight(ctx, p) //nolint:wrapcheck // the service names what failed
}

// forgeSignIn is the GitHub sign-in as the web handler reads it: the person is their forge account, seeing their
// repositories.
type forgeSignIn struct{ *signin.Service }

func (f forgeSignIn) Resolve(ctx context.Context, session string) (web.Signed, error) {
	a, err := f.Service.Resolve(ctx, session)
	if err != nil {
		return web.Signed{}, err //nolint:wrapcheck // the service names what failed
	}
	sight, err := f.Sight(ctx, a)
	return web.Signed{Person: a.Key(), Account: &a, Sight: sight}, err //nolint:wrapcheck // the service names what failed
}

func (f forgeSignIn) SignOut(ctx context.Context, session string) (string, error) {
	return "/", f.Service.SignOut(ctx, session) //nolint:wrapcheck // the service names what failed
}

// oidcSignIn is the OIDC sign-in as the web handler reads it: the person is their email, as a sign-in proxy named
// them, seeing every repository.
type oidcSignIn struct {
	*signin.OIDC
	*signin.Approvals
}

func (o oidcSignIn) Resolve(ctx context.Context, session string) (web.Signed, error) {
	email, approved, err := o.OIDC.Resolve(ctx, session)
	return web.Signed{Person: domain.Person(email), Approved: approved}, err //nolint:wrapcheck // the service names what failed
}

func (o oidcSignIn) ResolveBearer(ctx context.Context, token string) (web.Signed, error) {
	email, err := o.OIDC.ResolveBearer(ctx, token)
	return web.Signed{Person: domain.Person(email)}, err //nolint:wrapcheck // the service names what failed
}

func (o oidcSignIn) Authority() (string, []string) { return o.Issuer(), signin.BearerScopes() }

// cutoverPeople moves the people a sign-in proxy named to person keys, as own sign-in needs: agent to the agent
// service and any other name to the owner. It runs at each start and changes nothing once every value has moved.
func cutoverPeople(ctx context.Context, db *store.Store, owner domain.Person) error {
	return movePeople(ctx, db, func(p domain.Person) (domain.Person, error) {
		next := p.Cutover(owner)
		if next == "" && p != "" {
			return "", errors.New("sign-in: stored people need the owner's person key to move to; set PORTAL_OWNER_PERSON")
		}
		return next, nil
	})
}

// movePeople rewrites every stored person p to to(p), in one transaction.
func movePeople(ctx context.Context, db *store.Store, to func(domain.Person) (domain.Person, error)) error {
	counts, err := db.RewritePeople(ctx, to)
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
