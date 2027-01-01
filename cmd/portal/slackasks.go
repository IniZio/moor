package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/adapter/yamlfile"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// askCardStore keeps the card of each proposal in its task's Slack thread, and each press of its buttons, as claims, and
// reads the tasks, asks and threads a card is made from.
type askCardStore interface {
	ClaimAskCard(ctx context.Context, key string) (bool, error)
	KeepAskCard(ctx context.Context, key, ts string) (bool, error)
	LoseAskCard(ctx context.Context, key string) error
	ReleaseAskCard(ctx context.Context, key string) error
	AskCard(ctx context.Context, key string) (domain.ClaimRow, bool, error)
	ClaimPress(ctx context.Context, delivery string) (bool, error)
	ReleasePress(ctx context.Context, delivery string) error
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	Asks(ctx context.Context, id domain.TaskID) ([]domain.Ask, error)
	RepoSpecAt(ctx context.Context, repo domain.SettingsRepo, n int) (domain.SettingsVersion, error)
	taskThreads
}

// proposalDecider is the run page's answer route and its reading of a proposal, as web.Decider gives them.
type proposalDecider interface {
	Answer(ctx context.Context, id domain.TaskID, ask int64, answer string, by domain.Person, sight domain.Sight) (domain.Ask, error)
	Proposal(ctx context.Context, t domain.Task, c domain.SpecChange) web.ProposalView
}

// askCards shows each proposal of a task that has a Slack thread as a card in that thread, once, and decides a press of
// its buttons as the run page decides an answer. decider is set once the web parts are built; known is who moor knows a
// Slack account as, as a said line is checked.
type askCards struct {
	offRead
	poster  *slack.Poster
	store   askCardStore
	decider proposalDecider
	known   func(ctx context.Context, p domain.Person) (bool, error)
	public  string
	pause   func(ctx context.Context, d time.Duration) bool
}

func newAskCards(cfg config, botToken func(context.Context) (string, error), db askCardStore, show func(context.Context, func(context.Context))) *askCards {
	return &askCards{
		offRead: offRead{runner: show}, poster: &slack.Poster{API: slack.API, HTTP: &http.Client{Timeout: slackTimeout}, Token: botToken}, store: db,
		known: knownBySignIn(cfg.signIn.mode), public: strings.TrimRight(cfg.publicURL, "/"), pause: wallClock{}.Wait,
	}
}

// wired is front, whose presses of a proposal's buttons the cards decide through decider, the run page's.
func (c *askCards) wired(front *slackFront, decider proposalDecider) *slackFront {
	c.decider = decider
	front.reader = c.pressing(front.reader)
	return front
}

// carding is a, whose proposals show as cards in their tasks' Slack threads.
func (a asks) carding(c *askCards) asks {
	a.recorded, a.channels = c.recorded, c.channelRef
	return a
}

// channelRef is the Slack channel id as the bot sees it: its id and its name.
func (c *askCards) channelRef(ctx context.Context, id string) (slack.ChannelRef, error) {
	r := &slack.Reader{API: c.poster.API, HTTP: c.poster.HTTP, Token: c.poster.Token}
	return r.Channel(ctx, id) //nolint:wrapcheck // the adapter names the channel
}

// recorded hears each ask a task records: a created proposal posts its card, an answered one edits it. Both run off
// the caller, so a slow Slack holds no proposal and no answer.
func (c *askCards) recorded(ctx context.Context, id domain.TaskID, a domain.Ask, ev domain.AskEvent) {
	if a.Kind != domain.AskPropose {
		return
	}
	c.run(ctx, func(ctx context.Context) {
		if err := c.show(ctx, id, a.ID, ev == domain.AskCreated); err != nil {
			slog.WarnContext(ctx, "slack: show a proposal's card", "task", id, "ask", a.ID, "err", err)
		}
	})
}

func cardKey(id domain.TaskID, ask int64) string {
	return string(id) + "/" + strconv.FormatInt(ask, 10)
}

// show posts the card of ask in the Slack thread of its task, or edits the one posted. A task with no Slack thread gets
// nothing.
func (c *askCards) show(ctx context.Context, id domain.TaskID, ask int64, created bool) error {
	k, _, found, err := c.store.ThreadOfTask(ctx, id)
	if err != nil || !found || k.Surface != string(slack.Source) {
		return err //nolint:wrapcheck // the store names the task
	}
	at, err := slack.PlaceOf(k.Ref)
	if err != nil {
		return err //nolint:wrapcheck // the adapter names the key
	}
	if created {
		return c.post(ctx, at, id, ask)
	}
	return c.edit(ctx, at, id, ask)
}

// post posts the card once: of two replicas and a retry, one claims it.
func (c *askCards) post(ctx context.Context, at slack.Place, id domain.TaskID, ask int64) error {
	key := cardKey(id, ask)
	if won, err := c.store.ClaimAskCard(ctx, key); err != nil || !won {
		return err //nolint:wrapcheck // the store names the claim
	}
	t, a, err := c.load(ctx, id, ask)
	if err != nil {
		return errors.Join(err, c.store.ReleaseAskCard(ctx, key))
	}
	ts, err := c.poster.PostProposal(ctx, at, c.card(ctx, t, a))
	switch slack.OutcomeOf(ts, err).Sent {
	case slack.Posted:
		_, err = c.store.KeepAskCard(ctx, key, ts)
		return err //nolint:wrapcheck // the store names the claim
	case slack.NotPosted:
		return errors.Join(err, c.store.ReleaseAskCard(ctx, key))
	case slack.Unknown:
	}
	return errors.Join(err, c.store.LoseAskCard(ctx, key))
}

// edit makes the posted card say what the stored ask says now, once no post of it is in flight.
func (c *askCards) edit(ctx context.Context, at slack.Place, id domain.TaskID, ask int64) error {
	ts, err := c.posted(ctx, cardKey(id, ask))
	if err != nil || ts == "" {
		return err
	}
	t, a, err := c.load(ctx, id, ask)
	if err != nil {
		return err
	}
	return c.poster.EditProposal(ctx, at, ts, c.card(ctx, t, a)) //nolint:wrapcheck // the poster names the call
}

// posted is the timestamp of the card of key once its post settled, empty when none was posted or it was lost.
func (c *askCards) posted(ctx context.Context, key string) (string, error) {
	for {
		row, found, err := c.store.AskCard(ctx, key)
		if err != nil || !found {
			return "", err //nolint:wrapcheck // the store names the claim
		}
		switch claim := row.Within(row.ReadAt, statusSettles); claim.State {
		case domain.ClaimPosted:
			return claim.At, nil
		case domain.ClaimPosting:
		case domain.ClaimWon, domain.ClaimTakenOver, domain.ClaimStale, domain.ClaimLost:
			return "", nil
		}
		if !c.pause(ctx, statusLooks) {
			return "", fmt.Errorf("wait for the card of %s: %w", key, context.Cause(ctx))
		}
	}
}

func (c *askCards) load(ctx context.Context, id domain.TaskID, ask int64) (domain.Task, domain.Ask, error) {
	t, err := c.store.Load(ctx, id)
	if err != nil {
		return t, domain.Ask{}, fmt.Errorf("load task %s: %w", id, err)
	}
	list, err := c.store.Asks(ctx, id)
	if err != nil {
		return t, domain.Ask{}, fmt.Errorf("asks of %s: %w", id, err)
	}
	i := slices.IndexFunc(list, func(a domain.Ask) bool { return a.ID == ask })
	if i < 0 {
		return t, domain.Ask{}, fmt.Errorf("ask %d of %s: %w", ask, id, domain.ErrNotFound)
	}
	return t, list[i], nil
}

// card is the card of the stored ask a of t. Only an open proposal of a repository's settings, a task spec or a Box's
// lines may be decided on it, and only with no refusal and no third option; the card itself offers its buttons only when it shows the
// whole change.
func (c *askCards) card(ctx context.Context, t domain.Task, a domain.Ask) slack.Proposal {
	title, reason, _ := strings.Cut(strings.TrimSpace(a.Text), "\n")
	p := slack.Proposal{Task: t.ID, Ask: a.ID, Title: title, Reason: reason, Link: c.public + "/inbox?item=ask-" + strconv.FormatInt(a.ID, 10)}
	if a.Answered {
		p.Decided = decidedLine(a)
		p.Keys, p.KeysLink = c.keysToSet(ctx, t, a)
		return p
	}
	if !a.Open() || !onCard(a.Spec.Kind()) {
		return p
	}
	v := c.decider.Proposal(ctx, t, *a.Spec)
	p.Diff, p.Lines = v.Diff, v.Lines
	shown := true
	if a.Spec.SetsUp() {
		parts, err := heldChange(diffSides(v.Diff))
		p.ByKey, shown = parts, err == nil && len(parts) > 0
	}
	p.Decidable = shown && v.Read && v.Refusal == "" && len(v.Options) == 0
	return p
}

func onCard(k domain.SpecKind) bool {
	return k == domain.RepoSpecKind || k == domain.BoxKind || k.OfTaskSpec()
}

// decidedLine is what a decided card says: who applied or dropped it, or the page's words for an Apply gone stale.
func decidedLine(a domain.Ask) string {
	switch {
	case a.Applied():
		return "Applied by " + string(a.By)
	case a.Answer == domain.StaleAnswer && a.Spec != nil:
		return web.StaleLine(a)
	}
	return "Dropped by " + string(a.By)
}

// keysToSet are the secrets an applied proposal of a repository's settings named first, whose values are set on the
// repository's Keys tab, and that tab's address.
func (c *askCards) keysToSet(ctx context.Context, t domain.Task, a domain.Ask) ([]string, string) {
	if !a.Applied() || a.Spec == nil || a.Spec.Kind() != domain.RepoSpecKind || c.public == "" {
		return nil, ""
	}
	after, _, err := yamlfile.ReadRepoSpec([]byte(a.Spec.Text))
	if err != nil {
		return nil, ""
	}
	var before domain.RepoSpec
	if a.Spec.Base > 0 {
		if v, err := c.store.RepoSpecAt(ctx, t.SettingsRepo(), a.Spec.Base); err == nil {
			before, _, _ = yamlfile.ReadRepoSpec([]byte(v.Text))
		}
	}
	had := before.SecretNames()
	added := slices.DeleteFunc(after.SecretNames(), func(n string) bool { return slices.Contains(had, n) })
	if len(added) == 0 {
		return nil, ""
	}
	return added, c.public + "/repositories/" + string(t.Repo.Host) + "/" + string(t.Repo.Path) + "/keys"
}
