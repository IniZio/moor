package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/settings"
)

const (
	// slackAppSecret is the organisation secret that holds the Slack app's app-level token, which opens the socket.
	slackAppSecret = "slack-app"
	// slackReadEvery is how often a replica reads the Slack deliveries kept and not read yet, besides after each keep.
	slackReadEvery = 5 * time.Second
	// slackLinkEvery is how long a replica waits to look for the app-level token again after Slack refused it or there
	// was none.
	slackLinkEvery = time.Minute
)

// slackFront is one replica's link to Slack: its socket, which keeps each envelope before acknowledging it, and the
// passes that read, route and finish what was kept.
type slackFront struct {
	sock      *slack.Socket
	reader    inbound.SaidReader
	events    *inbound.Service
	links     surfaceLinks
	readEvery time.Duration
	linkEvery time.Duration
	nudge     chan struct{}
}

// surfaceLinks keeps why a replica's link to a chat surface is not open, for Settings to show.
type surfaceLinks interface {
	SetSurfaceLink(ctx context.Context, surface, reason string, at time.Time) error
}

// slackSetup is what a front is made of: the Web API's address, the two tokens it reads at each use, the settings it
// asks which repositories a line names, the inbound service and where it keeps the link's state.
type slackSetup struct {
	api      string
	appToken func(ctx context.Context) (string, error)
	botToken func(ctx context.Context) (string, error)
	repos    slack.Repos
	events   *inbound.Service
	links    surfaceLinks
}

func newSlackFront(c slackSetup) *slackFront {
	hc := &http.Client{Timeout: slackTimeout}
	f := &slackFront{
		reader: keptEnvelopes{&slack.Reader{API: c.api, HTTP: hc, Token: c.botToken, Repos: c.repos}},
		events: c.events, links: c.links, readEvery: slackReadEvery, linkEvery: slackLinkEvery, nudge: make(chan struct{}, 1),
	}
	f.sock = &slack.Socket{API: c.api, HTTP: hc, Token: c.appToken, Handle: f.keep, Greeted: func(ctx context.Context) { f.note(ctx, "") }}
	return f
}

// run keeps the link and the passes going until ctx ends, and returns once both stopped.
func (f *slackFront) run(ctx context.Context) {
	var passes sync.WaitGroup
	passes.Go(func() { f.read(ctx) })
	f.link(ctx)
	passes.Wait()
}

// link runs the socket. With no app-level token, or one Slack refuses, there is no socket: the reason is kept for
// Settings and the replica looks again after linkEvery, serving on meanwhile.
func (f *slackFront) link(ctx context.Context) {
	for {
		err := f.sock.Run(ctx)
		if ctx.Err() != nil {
			return
		}
		f.note(ctx, "Slack is not connected: "+domain.SourceReason(err))
		if !(wallClock{}).Wait(ctx, f.linkEvery) {
			return
		}
	}
}

func (f *slackFront) note(ctx context.Context, reason string) {
	if err := f.links.SetSurfaceLink(ctx, string(slack.Source), reason, time.Now()); err != nil && ctx.Err() == nil {
		slog.Warn("slack: keep the link's state", "err", err)
	}
}

// keep stores an envelope as it came, which is all the socket waits for before it acknowledges it, and wakes a pass.
func (f *slackFront) keep(ctx context.Context, env slack.Envelope) error {
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("keep envelope %s: %w", env.ID, err)
	}
	if err := f.events.Keep(ctx, domain.InboundEvent{Source: slack.Source, DeliveryID: slack.Key(env), Event: env.Type, Body: body}); err != nil {
		return err //nolint:wrapcheck // the service names the delivery
	}
	select {
	case f.nudge <- struct{}{}:
	default:
	}
	return nil
}

func (f *slackFront) read(ctx context.Context) {
	t := time.NewTicker(f.readEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.nudge:
		case <-t.C:
		}
		f.events.ReadKept(ctx, slack.Source, f.reader)
	}
}

// portalSlack is the portal's link to Slack: the socket opens on the organisation secret slack-app, the bot token is the
// secret slack, and a line names the repositories whose settings name its channel.
func portalSlack(svc *settings.Service, db *store.Store, repos *settings.RepoList, events *inbound.Service) *slackFront {
	return newSlackFront(slackSetup{
		api: slack.API, appToken: orgSecret(svc, slackAppSecret), botToken: orgSecret(svc, string(domain.NotifySlack)),
		repos: slackRepos{allowed: repos.Allowed, spec: latestSpec(db)}, events: events, links: db,
	})
}

// orgSecret reads the value of the organisation secret name at each call, never kept or shown.
func orgSecret(svc *settings.Service, name string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		return svc.OrgSecret(ctx, domain.SecretKey(name, domain.FieldValue))
	}
}

// keptEnvelopes reads a kept Slack delivery back into its envelope for the adapter.
type keptEnvelopes struct{ r *slack.Reader }

func (k keptEnvelopes) Read(ctx context.Context, ev domain.InboundEvent) (domain.Inbound, error) {
	var env slack.Envelope
	if err := json.Unmarshal(ev.Body, &env); err != nil {
		return domain.Inbound{}, fmt.Errorf("read kept delivery %s: %w", ev.DeliveryID, err)
	}
	return k.r.Read(ctx, env) //nolint:wrapcheck // the adapter names what it read
}

// slackRepos answers the reader from the settings: the allowed repositories, and those whose repository settings name a
// channel in their slack key, by its id or by #name.
type slackRepos struct {
	allowed func(ctx context.Context) ([]domain.Repo, error)
	spec    func(ctx context.Context, repo domain.Repo) (domain.RepoSpec, error)
}

func (r slackRepos) Allowed(ctx context.Context) ([]domain.Repo, error) { return r.allowed(ctx) }

func (r slackRepos) InChannel(ctx context.Context, c slack.ChannelRef) ([]domain.Repo, error) {
	all, err := r.allowed(ctx)
	if err != nil {
		return nil, err
	}
	var in []domain.Repo
	for _, repo := range all {
		s, err := r.spec(ctx, repo)
		if err != nil {
			return nil, err
		}
		if namesChannel(s.Channel, c) {
			in = append(in, repo)
		}
	}
	return in, nil
}

func namesChannel(channel string, c slack.ChannelRef) bool {
	channel = strings.TrimSpace(channel)
	return channel != "" && (channel == c.ID || (c.Name != "" && strings.EqualFold(strings.TrimPrefix(channel, "#"), c.Name)))
}

// knownBySignIn is who moor knows a Slack account as: under OpenID sign-in a person is their email, so an email is a
// person; under any other sign-in a person is no email, so none is. An account is matched by its email alone, never by
// its name.
func knownBySignIn(mode string) func(context.Context, domain.Person) (bool, error) {
	return func(_ context.Context, p domain.Person) (bool, error) {
		return mode == signInOIDC && p.Kind() == domain.PersonNamed && strings.Contains(string(p), "@"), nil
	}
}

// saidStore is the store as the inbound service keeps a chat surface's deliveries.
type saidStore struct{ *store.Store }

func (s saidStore) InSaidTx(ctx context.Context, fn func(inbound.SaidTx) error) error {
	if err := s.InTx(ctx, func(tx *store.Store) error { return fn(tx) }); err != nil {
		return fmt.Errorf("transaction: %w", err)
	}
	return nil
}
