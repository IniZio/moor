package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/inbound"
	"github.com/IniZio/moor/internal/settings"
)

const (
	// slackAppSecret is the organisation secret that holds the Slack app's app-level token, which opens the socket.
	slackAppSecret = domain.SlackAppSecret
	// slackReadEvery is how often a replica reads the Slack deliveries kept and not read yet, besides after each keep.
	slackReadEvery = 5 * time.Second
	// slackLinkEvery is how long a replica waits to offer Slack the app-level token again after Slack refused it, unless
	// the secret holds another by then.
	slackLinkEvery = time.Minute
	// slackAbsentEvery is how often a replica reads the slack-app secret again while it has no link to keep, and while
	// its link is open: one indexed read each. Saving, replacing or removing the secret reaches every replica within it.
	slackAbsentEvery = 5 * time.Second
)

// errTokenChanged ends a link whose app-level token the secret no longer holds.
var errTokenChanged = errors.New("the app-level token changed")

// slackFront is one replica's link to Slack: its socket, which keeps each envelope before acknowledging it, and the
// passes that read, route and finish what was kept.
type slackFront struct {
	sock        *slack.Socket
	reader      inbound.SaidReader
	events      *inbound.Service
	links       surfaceLinks
	readEvery   time.Duration
	linkEvery   time.Duration
	absentEvery time.Duration
	wait        func(ctx context.Context, d time.Duration) bool
	nudge       chan struct{}
	// used is the token the link in hand was opened with, nil while none was read.
	used atomic.Pointer[string]
}

// surfaceLinks keeps why a chat surface is not working, for Settings to show: why a link is not open, and each scope
// the surface's app lacks. A replica's own memory of what it wrote is never the state, so every write is decided by the
// store.
type surfaceLinks interface {
	SetSurfaceLink(ctx context.Context, surface, reason string, at time.Time) error
	SetScopeFault(ctx context.Context, surface, scopes, reason string, at time.Time) error
	ClearHeldScopeFaults(ctx context.Context, surface string, held []string) error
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
		events: c.events, links: c.links, readEvery: slackReadEvery, linkEvery: slackLinkEvery, absentEvery: slackAbsentEvery,
		wait: wallClock{}.Wait, nudge: make(chan struct{}, 1),
	}
	f.sock = &slack.Socket{API: c.api, HTTP: hc, Token: c.appToken, Handle: f.keep}
	f.reader = keptEnvelopes{&slack.Reader{API: c.api, HTTP: hc, Token: c.botToken, Repos: c.repos, Held: f.holds}, f.links}
	return f
}

// run keeps the link going until ctx ends, with the passes beside each socket Slack greeted.
func (f *slackFront) run(ctx context.Context) { f.link(ctx, f.read) }

// link runs the socket. With no app-level token, or one Slack refuses, there is no socket and no pass: the reason is
// kept for Settings, and the replica reads the secret each absentEvery until it holds a token to try, serving on
// meanwhile. A link whose token the secret no longer holds ends at once and is tried again on the secret's new state.
func (f *slackFront) link(ctx context.Context, passes func(context.Context)) {
	for {
		err := f.session(ctx, passes)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errTokenChanged) {
			continue
		}
		f.note(ctx, domain.SlackNotConnected+domain.SourceReason(err))
		if !f.await(ctx, errors.Is(err, domain.ErrNotFound)) {
			return
		}
	}
}

// await reads the secret each absentEvery until it holds a token other than the one the last link was opened with. A
// token Slack refused is offered again after linkEvery all the same, as Slack may have been at fault. With no token it
// waits absentEvery once: the next session reads the secret and keeps the reason again, which writes nothing while the
// row holds it and takes the row back from a replica that connected. It says false once ctx ended.
func (f *slackFront) await(ctx context.Context, absent bool) bool {
	if absent {
		return f.wait(ctx, f.absentEvery)
	}
	tried := f.used.Load()
	for waited := time.Duration(0); waited < f.linkEvery; waited += f.absentEvery {
		if !f.wait(ctx, f.absentEvery) {
			return false
		}
		if tok, err := f.sock.Token(ctx); err == nil && (tried == nil || tok != *tried) {
			return true
		}
	}
	return ctx.Err() == nil
}

// watch reads the secret each absentEvery while a link is open, and ends the link by end once the secret holds no token
// or another than the one the link was opened with.
func (f *slackFront) watch(ctx context.Context, read func(context.Context) (string, error), end context.CancelCauseFunc) {
	for f.wait(ctx, f.absentEvery) {
		used := f.used.Load()
		if used == nil {
			continue
		}
		if tok, err := read(ctx); errors.Is(err, domain.ErrNotFound) || (err == nil && tok != *used) {
			end(errTokenChanged)
			return
		}
	}
}

// session runs the socket until it gives up, and the passes from Slack's first greeting until then. The token each
// link is opened with is kept in used, and from that greeting the secret is read beside the link, which ends with
// errTokenChanged when it no longer holds that token. A try that opens no link keeps that Slack cannot be reached.
func (f *slackFront) session(ctx context.Context, passes func(context.Context)) error {
	sctx, cancel := context.WithCancelCause(ctx)
	var running sync.WaitGroup
	var once sync.Once
	f.used.Store(nil)
	sock := *f.sock
	read := sock.Token
	sock.Token = func(c context.Context) (string, error) {
		tok, err := read(c)
		if err != nil {
			f.used.Store(nil)
			return tok, err
		}
		f.used.Store(&tok)
		return tok, nil
	}
	sock.Greeted = func(gctx context.Context) {
		f.note(gctx, "")
		once.Do(func() {
			running.Go(func() { f.watch(sctx, read, cancel) })
			if passes != nil {
				running.Go(func() { passes(sctx) })
			}
		})
	}
	sock.Down = func(dctx context.Context) { f.note(dctx, domain.SlackUnreachable) }
	err := sock.Run(sctx)
	if cause := context.Cause(sctx); errors.Is(cause, errTokenChanged) {
		err = cause
	}
	cancel(nil)
	running.Wait()
	return err
}

// note keeps why the link is not open, empty once it is. The store writes only when the reason differs from the one it holds.
func (f *slackFront) note(ctx context.Context, reason string) {
	if err := f.links.SetSurfaceLink(ctx, string(slack.Source), reason, time.Now()); err != nil && ctx.Err() == nil {
		slog.Warn("slack: keep the link's state", "err", err)
	}
}

// holds ends the scope faults of the scopes the Slack app was seen to hold.
func (f *slackFront) holds(ctx context.Context, held []string) {
	if err := f.links.ClearHeldScopeFaults(ctx, string(slack.Source), held); err != nil && ctx.Err() == nil {
		slog.Warn("slack: clear the scope faults", "err", err)
	}
}

// keepScopeFault keeps what err says, with what words before it, as a scope fault of the Slack app, when err is Slack
// refusing a call for want of a scope. It says whether it was.
func keepScopeFault(ctx context.Context, links surfaceLinks, what string, err error) bool {
	needed, ok := slack.ScopeNeeded(err)
	if !ok {
		return false
	}
	reason, _ := slack.ScopeFault(err)
	if err := links.SetScopeFault(ctx, string(slack.Source), needed, what+reason, time.Now()); err != nil && ctx.Err() == nil {
		slog.Warn("slack: keep the scope fault", "err", err)
	}
	return true
}

// keep stores an envelope as it came, which is all the socket waits for before it acknowledges it, and wakes a pass.
func (f *slackFront) keep(ctx context.Context, env slack.Envelope) error {
	ev := domain.InboundEvent{Source: slack.Source, DeliveryID: slack.Key(env), Event: env.Type}
	if in, skip := slack.Ignored(env); skip {
		ev.Outcome = in.Ignored
	} else if body, err := json.Marshal(env); err != nil {
		return fmt.Errorf("keep envelope %s: %w", env.ID, err)
	} else {
		ev.Body = body
	}
	if err := f.events.Keep(ctx, ev); err != nil {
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
		repos: newSlackRepos(repos.Allowed, latestSpec(db), slog.Default()), events: events, links: db,
	})
}

// orgSecret reads the value of the organisation secret name at each call, never kept or shown.
func orgSecret(svc *settings.Service, name string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		return svc.OrgSecret(ctx, domain.SecretKey(name, domain.FieldValue))
	}
}

// keptEnvelopes reads a kept Slack delivery back into its envelope for the adapter. A mention Slack's lookups refused for
// want of a scope of the Slack app is kept as a fault for Settings to show under the slack-app row. It ends when a
// lookup shows the Slack app holds a scope it names, which the reader reports as it looks.
type keptEnvelopes struct {
	r     *slack.Reader
	links surfaceLinks
}

func (k keptEnvelopes) Read(ctx context.Context, ev domain.InboundEvent) (domain.Inbound, error) {
	var env slack.Envelope
	if err := json.Unmarshal(ev.Body, &env); err != nil {
		return domain.Inbound{}, fmt.Errorf("read kept delivery %s: %w", ev.DeliveryID, err)
	}
	in, err := k.r.Read(ctx, env)
	keepScopeFault(ctx, k.links, "Slack mentions are not read: ", err)
	return in, err //nolint:wrapcheck // the adapter names what it read
}

// slackRepos answers the reader from the settings: the allowed repositories, and those whose repository settings name a
// channel in their slack key, by its id or by #name. A repository whose settings do not read names no channel, and is
// logged once by its name and error.
type slackRepos struct {
	allowed func(ctx context.Context) ([]domain.Repo, error)
	spec    func(ctx context.Context, repo domain.Repo) (domain.RepoSpec, error)
	log     *slog.Logger
	logged  *sync.Map
}

func newSlackRepos(allowed func(context.Context) ([]domain.Repo, error), spec func(context.Context, domain.Repo) (domain.RepoSpec, error), log *slog.Logger) slackRepos {
	return slackRepos{allowed: allowed, spec: spec, log: log, logged: &sync.Map{}}
}

func (r slackRepos) Allowed(ctx context.Context) ([]domain.Repo, error) { return r.allowed(ctx) }

func (r slackRepos) InChannel(ctx context.Context, c slack.ChannelRef) ([]domain.Repo, error) {
	in, _, err := r.channelRepos(ctx, c)
	return in, err
}

// DefaultsIn are the repositories among the channel's whose slack key marks them its default.
func (r slackRepos) DefaultsIn(ctx context.Context, c slack.ChannelRef) ([]domain.Repo, error) {
	_, marked, err := r.channelRepos(ctx, c)
	return marked, err
}

// channelRepos are the repositories whose slack key names the channel, and those of them that mark it their default.
func (r slackRepos) channelRepos(ctx context.Context, c slack.ChannelRef) (in, marked []domain.Repo, err error) {
	all, err := r.allowed(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, repo := range all {
		s, err := r.spec(ctx, repo)
		if err != nil {
			r.unreadable(repo, err)
			continue
		}
		if namesChannel(s.Slack.Channel, c) {
			in = append(in, repo)
			if s.Slack.Default {
				marked = append(marked, repo)
			}
		}
	}
	return in, marked, nil
}

func (r slackRepos) unreadable(repo domain.Repo, err error) {
	if r.logged != nil {
		if _, seen := r.logged.LoadOrStore(repo.String()+" "+err.Error(), true); seen {
			return
		}
	}
	cmp.Or(r.log, slog.Default()).Warn("slack: a repository's settings do not read, so it names no channel", "repo", repo.String(), "err", err)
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

func (s saidStore) InSaidTx(ctx context.Context, fn func(inbound.Tx) error) error {
	if err := s.InTx(ctx, func(tx *store.Store) error { return fn(tx) }); err != nil {
		return fmt.Errorf("transaction: %w", err)
	}
	return nil
}
