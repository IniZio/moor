package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
)

// slackRetryMost is the longest Retry-After moor waits out for its one more try of a call Slack rate limited. Two calls
// of slackTimeout and this wait fit in the minute a show runs within; a longer wait is told on the task instead.
const slackRetryMost = 20 * time.Second

// statusStore keeps the message each thread has for its status: who may post it, and the timestamp of what was posted.
type statusStore interface {
	// ClaimStatus takes the right to post a thread's status, once; KeepStatus stores its timestamp; ReleaseStatus gives
	// the claim back when Slack refused the post.
	ClaimStatus(ctx context.Context, k domain.ThreadKey) (bool, error)
	KeepStatus(ctx context.Context, k domain.ThreadKey, ref string) (bool, error)
	ReleaseStatus(ctx context.Context, k domain.ThreadKey) error
	ThreadStatus(ctx context.Context, k domain.ThreadKey) (string, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
}

// taskNotes puts a row on a task that its page shows.
type taskNotes interface {
	RecordNote(ctx context.Context, id domain.TaskID, text string) (task.Outcome, error)
}

// statusSetup is what a slackStatus is made of: the Web API's address, the bot token it reads at each call, its store,
// the repositories the organisation allows and the portal's public address.
type statusSetup struct {
	api       string
	botToken  func(ctx context.Context) (string, error)
	store     statusStore
	allowed   func(ctx context.Context) ([]domain.Repo, error)
	publicURL string
}

// slackStatus shows a Slack thread's people what a route decided. Each thread keeps one message of its own: the card that
// asks which repository, which the start turns into the status of the task, and which its end edits. It is never
// posted twice, by two replicas, a redelivery or a restart. Everything it says is for the whole channel, but a note.
// Every call it makes runs off its caller, after the caller's transaction committed, so a slow Slack holds no delivery
// and no task's move. notes, when set, takes the row that says why a thread shows no status.
type slackStatus struct {
	offRead
	poster  *slack.Poster
	store   statusStore
	allowed func(ctx context.Context) ([]domain.Repo, error)
	public  string
	notes   taskNotes
	pause   func(ctx context.Context, d time.Duration) bool
}

func newSlackStatus(c statusSetup) *slackStatus {
	return &slackStatus{
		poster: &slack.Poster{API: c.api, HTTP: &http.Client{Timeout: slackTimeout}, Token: c.botToken}, store: c.store,
		allowed: c.allowed, public: strings.TrimRight(c.publicURL, "/"), pause: wallClock{}.Wait,
	}
}

// portalSlackStatus is the portal's cards: the bot token is the secret slack, as the front's lookups use it.
func portalSlackStatus(svc *settings.Service, db statusStore, allowed func(context.Context) ([]domain.Repo, error), publicURL string) *slackStatus {
	return newSlackStatus(statusSetup{api: slack.API, botToken: orgSecret(svc, string(domain.NotifySlack)), store: db, allowed: allowed, publicURL: publicURL})
}

// withSlackCards gives the task service the watcher that edits a status when its task ends, and gives back the cards.
// Both run their calls to Slack through show, off their caller.
func withSlackCards(tasks *task.Service, svc *settings.Service, db interface {
	statusStore
	taskThreads
}, allowed func(context.Context) ([]domain.Repo, error), publicURL string, show func(context.Context, func(context.Context)),
) (*task.Service, *slackStatus) {
	cards := portalSlackStatus(svc, db, allowed, publicURL)
	cards.runner, cards.notes = show, tasks
	ends := slackEnds(db, cards)
	ends.runner = show
	tasks.NotifyMoved(ends.moved)
	return tasks, cards
}

// slackEnds is the watcher of the tasks that end, with Slack as its one editor so far.
func slackEnds(db taskThreads, s *slackStatus) *endEdits {
	return newEndEdits(db, map[string]endEditor{string(slack.Source): s})
}

// Show shows a card once, off the read pass. A card that cannot be shown is logged and costs the route nothing; a status
// Slack did not post is told on its task.
func (s *slackStatus) Show(ctx context.Context, c domain.Card) {
	s.run(ctx, func(ctx context.Context) {
		at, err := slack.PlaceOf(c.Thread.Ref)
		if err == nil {
			err = s.retried(ctx, func(ctx context.Context) error { return s.show(ctx, c, at) })
		}
		if err != nil {
			slog.WarnContext(ctx, "slack: show a card", "thread", c.Thread.Ref, "kind", c.Kind, "err", err)
		}
		if c.Kind == domain.CardStatus {
			s.told(ctx, c.Task, err, "The Slack thread shows no status, as ")
		}
	})
}

// retried makes call, and once more after the Retry-After of an HTTP 429 no longer than slackRetryMost. Slack did nothing
// on a 429, and the call gave its claim back, so the second try cannot post twice.
func (s *slackStatus) retried(ctx context.Context, call func(context.Context) error) error {
	err := call(ctx)
	if o := slack.OutcomeOf("", err); o.Sent == slack.NotPosted && o.After > 0 && o.After <= slackRetryMost && s.pause(ctx, o.After) {
		err = call(ctx)
	}
	return err
}

// told puts on the task why its thread does not show what lead says, when Slack did not take the call. Its claim was
// given back, so the next mention in the thread posts the status.
func (s *slackStatus) told(ctx context.Context, id domain.TaskID, err error, lead string) {
	o := slack.OutcomeOf("", err)
	if s.notes == nil || id == "" || o.Sent != slack.NotPosted {
		return
	}
	if _, err := s.notes.RecordNote(ctx, id, lead+o.Reason+". Mention moor in the thread to post it again."); err != nil {
		slog.WarnContext(ctx, "slack: tell the task its status was not posted", "task", id, "err", err)
	}
}

func (s *slackStatus) show(ctx context.Context, c domain.Card, at slack.Place) error {
	switch c.Kind {
	case domain.CardAsk:
		return s.ask(ctx, c, at)
	case domain.CardStatus:
		return s.started(ctx, c, at)
	case domain.CardNote:
		return s.note(ctx, c, at)
	}
	return fmt.Errorf("card kind %d: %w", c.Kind, errNoCard)
}

var errNoCard = errors.New("no such card")

// ask posts the card that asks which repository, unless the thread has a message already: a second try of the starter
// finds the first card still there to press.
func (s *slackStatus) ask(ctx context.Context, c domain.Card, at slack.Place) error {
	if claimed, err := s.store.ClaimStatus(ctx, c.Thread); err != nil || !claimed {
		return err //nolint:wrapcheck // the store names the thread
	}
	choices := c.Choices
	if len(choices) == 0 {
		var err error
		if choices, err = s.allowed(ctx); err != nil {
			return errors.Join(fmt.Errorf("allowed repositories: %w", err), s.store.ReleaseStatus(ctx, c.Thread))
		}
	}
	ts, err := s.poster.PostAsk(ctx, at, slack.Ask{Starter: c.Starter, Choices: choices, Every: len(c.Choices) == 0})
	return s.kept(ctx, c.Thread, ts, err)
}

// started turns the thread's card into the status of its task, or posts the status when no card was posted. A thread
// whose message was posted and its timestamp lost gets nothing more.
func (s *slackStatus) started(ctx context.Context, c domain.Card, at slack.Place) error {
	ref, err := s.store.ThreadStatus(ctx, c.Thread)
	if err != nil {
		return err //nolint:wrapcheck // the store names the thread
	}
	t, err := s.store.Load(ctx, c.Task)
	if err != nil {
		return fmt.Errorf("load task %s: %w", c.Task, err)
	}
	status := s.statusOf(t, c.Starter)
	switch ref {
	case "":
		if claimed, err := s.store.ClaimStatus(ctx, c.Thread); err != nil || !claimed {
			return err //nolint:wrapcheck // the store names the thread
		}
		ts, err := s.poster.PostStatus(ctx, at, status)
		return s.kept(ctx, c.Thread, ts, err)
	case domain.StatusPosting:
		return errLostStatus
	}
	return s.poster.EditStatus(ctx, at, ref, status) //nolint:wrapcheck // the poster names the call
}

var errLostStatus = errors.New("the thread's message was posted and its timestamp was lost, so it is not posted again")

// kept stores the timestamp of the message a claim posted. A post Slack did not make, refused or rate limited, is given
// back, so a later try posts it; one Slack may have made stays claimed.
func (s *slackStatus) kept(ctx context.Context, k domain.ThreadKey, ts string, posted error) error {
	switch slack.OutcomeOf(ts, posted).Sent {
	case slack.Posted:
		if _, err := s.store.KeepStatus(ctx, k, ts); err != nil {
			return fmt.Errorf("keep the timestamp %s of thread %s: %w", ts, k.Ref, err)
		}
		return nil
	case slack.NotPosted:
		return errors.Join(posted, s.store.ReleaseStatus(ctx, k))
	case slack.Unknown:
	}
	return posted
}

// note says something to one person in the thread. A refused start that lacks an agent key says where to add it.
func (s *slackStatus) note(ctx context.Context, c domain.Card, at slack.Place) error {
	if c.Who == "" {
		return nil
	}
	text := c.Text
	if c.Key != "" && s.public != "" {
		text = strings.TrimSuffix(text, ".") + ". Add it in moor: <" + s.public + "/settings/keys?set=" + url.QueryEscape(c.Key) + ">."
	}
	return s.poster.Whisper(ctx, at, c.Who, text) //nolint:wrapcheck // the poster names the call
}

// statusOf is the status line of a task that runs: its repository, what its starter asked, whose key it runs on and what
// it may do there.
func (s *slackStatus) statusOf(t domain.Task, starter string) slack.Status {
	_, own := t.KeyHolder()
	link := ""
	if s.public != "" {
		link = s.public + "/tasks/" + url.PathEscape(string(t.ID))
	}
	return slack.Status{State: slack.StatusRunning, Repo: t.Repo, Title: titleOf(domain.PromptText(t.Prompt)), Starter: starter, OwnKey: own, Access: accessOf(t), Link: link}
}

// titleOf is the first line of what the starter asked, with a capital.
func titleOf(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	r, n := utf8.DecodeRuneInString(line)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + line[n:]
}

// accessWords say what each grant on the task's own repository lets it do, in the order a person reads them.
var accessWords = []struct {
	action domain.ForgeAction
	words  string
}{
	{domain.ForgeRead, "read"},
	{domain.ForgePush, "push"},
	{domain.ForgePullRequest, "open pull requests"},
	{domain.ForgeComment, "comment"},
	{domain.ForgeReview, "review"},
	{domain.ForgeLabel, "label"},
}

// accessOf says what the task may do on its repository, such as "may read and push", empty when its grants say nothing.
func accessOf(t domain.Task) string {
	var words []string
	for _, r := range t.Repos {
		if r.Repo != t.Repo {
			continue
		}
		for _, a := range accessWords {
			if containsAction(r.Actions, a.action) {
				words = append(words, a.words)
			}
		}
	}
	switch len(words) {
	case 0:
		return ""
	case 1:
		return "may " + words[0]
	}
	return "may " + strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func containsAction(list []domain.ForgeAction, a domain.ForgeAction) bool {
	for _, x := range list {
		if x == a {
			return true
		}
	}
	return false
}
