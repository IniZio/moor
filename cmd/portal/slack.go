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
	// slackAbsentEvery is how long a replica with no app-level token waits to try again, and how often a replica says
	// again the reason it keeps.
	slackAbsentEvery = 5 * time.Minute
	// slackLookEvery is how often a replica with no link open, or with one open, reads the slack-app secret: one indexed
	// read. Saving, replacing or removing the secret reaches every replica within it.
	slackLookEvery = 5 * time.Second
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
	lookEvery   time.Duration
	// wait is the clock of the tries, look the clock of the reads of the secret between and beside them.
	wait  func(ctx context.Context, d time.Duration) bool
	look  func(ctx context.Context, d time.Duration) bool
	nudge chan struct{}
	// seen is what the last read of the secret found, nil before one did.
	seen atomic.Pointer[string]
	// wrote is the reason the replica last wrote, nil before it wrote one, and waited how long it waited since.
	wrote  *string
	waited time.Duration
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
		lookEvery: slackLookEvery, wait: wallClock{}.Wait, look: wallClock{}.Wait, nudge: make(chan struct{}, 1),
	}
	f.sock = &slack.Socket{API: c.api, HTTP: hc, Token: c.appToken, Handle: f.keep}
	f.reader = keptEnvelopes{&slack.Reader{API: c.api, HTTP: hc, Token: c.botToken, Repos: c.repos, Held: f.holds}, f.links}
	return f
}

// run keeps the link going until ctx ends, with the passes beside each socket Slack greeted.
func (f *slackFront) run(ctx context.Context) { f.link(ctx, f.read) }

// link runs the socket. With no app-level token, or one Slack refuses, there is no socket and no pass: the reason is
// kept for Settings, and the replica tries again after absentEvery or linkEvery, or sooner once the secret changes,
// serving on meanwhile. A link whose token the secret no longer holds ends at once and is tried again on the secret's
// new state.
func (f *slackFront) link(ctx context.Context, passes func(context.Context)) {
	for {
		err := f.session(ctx, passes)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errTokenChanged) {
			continue
		}
		f.note(ctx, "Slack is not connected: "+domain.SourceReason(err))
		every := f.linkEvery
		if errors.Is(err, domain.ErrNotFound) {
			every = f.absentEvery
		}
		if !f.await(ctx, every) {
			return
		}
	}
}

// await waits every, or less once a look finds the secret changed since the last session read it. The looks run on
// their own clock. It says false once ctx ended.
func (f *slackFront) await(ctx context.Context, every time.Duration) bool {
	wctx, changed := context.WithCancel(ctx)
	var looking sync.WaitGroup
	looking.Go(func() { f.watch(wctx, f.sock.Token, changed) })
	if f.wait(wctx, every) {
		f.waited += every
	}
	changed()
	looking.Wait()
	return ctx.Err() == nil
}

// watch reads the secret each lookEvery until ctx ends, and calls end once it holds another state than the last
// session read. A read that fails for another reason, such as the database's, says nothing of the secret.
func (f *slackFront) watch(ctx context.Context, read func(context.Context) (string, error), end func()) {
	for f.look(ctx, f.lookEvery) {
		state, ok := secretState(read(ctx))
		if seen := f.seen.Load(); ok && (seen == nil || state != *seen) {
			end()
			return
		}
	}
}

// secretState names what a read of the secret found: the token, or that there is none or it does not open. It says
// false for any other failure.
func secretState(tok string, err error) (string, bool) {
	switch {
	case err == nil:
		return tok, true
	case errors.Is(err, domain.ErrNotFound):
		return "\x00absent", true
	case errors.Is(err, domain.ErrUnreadableSecret):
		return "\x00unreadable", true
	}
	return "", false
}

// session runs the socket until it gives up, and the passes from Slack's first greeting until then. What each read of
// the secret found is kept in seen, and from that greeting the secret is looked at beside the link, which ends with
// errTokenChanged when it no longer holds that token.
func (f *slackFront) session(ctx context.Context, passes func(context.Context)) error {
	sctx, cancel := context.WithCancelCause(ctx)
	var running sync.WaitGroup
	var once sync.Once
	f.seen.Store(nil)
	sock := *f.sock
	read := sock.Token
	sock.Token = func(c context.Context) (string, error) {
		tok, err := read(c)
		if state, ok := secretState(tok, err); ok {
			f.seen.Store(&state)
		}
		return tok, err
	}
	sock.Greeted = func(gctx context.Context) {
		f.note(gctx, "")
		once.Do(func() {
			running.Go(func() { f.watch(sctx, read, func() { cancel(errTokenChanged) }) })
			if passes != nil {
				running.Go(func() { passes(sctx) })
			}
		})
	}
	err := sock.Run(sctx)
	if cause := context.Cause(sctx); errors.Is(cause, errTokenChanged) {
		err = cause
	}
	cancel(nil)
	running.Wait()
	return err
}

// note keeps why the link is not open, empty once it is. A replica writes a reason other than the one it last wrote,
// and the same one again only once absentEvery has passed in waits since, so a row another replica changed comes back.
// The store writes nothing when the row holds the reason already.
func (f *slackFront) note(ctx context.Context, reason string) {
	if f.wrote != nil && *f.wrote == reason && f.waited < f.absentEvery {
		return
	}
	if err := f.links.SetSurfaceLink(ctx, string(slack.Source), reason, time.Now()); err != nil {
		if ctx.Err() == nil {
			slog.Warn("slack: keep the link's state", "err", err)
		}
		return
	}
	f.wrote, f.waited = &reason, 0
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
	spec    func(ctx context.Context, sr domain.SettingsRepo) (domain.RepoSpec, error)
	log     *slog.Logger
	logged  *sync.Map
}

func newSlackRepos(allowed func(context.Context) ([]domain.Repo, error), spec func(context.Context, domain.SettingsRepo) (domain.RepoSpec, error), log *slog.Logger) slackRepos {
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
		s, err := r.spec(ctx, domain.RepoSettings(repo))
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
