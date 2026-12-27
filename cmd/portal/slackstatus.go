package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IniZio/moor/internal/adapter/slack"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/settings"
	"github.com/IniZio/moor/internal/task"
)

// slackShowEvery is how long showing one card, or editing one status at an end, may take.
const slackShowEvery = 30 * time.Second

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

// statusSetup is what a slackStatus is made of: the Web API's address, the bot token it reads at each call, its store,
// the repositories the organisation allows, the portal's public address, and whether the Slack link is up.
type statusSetup struct {
	api       string
	botToken  func(ctx context.Context) (string, error)
	store     statusStore
	allowed   func(ctx context.Context) ([]domain.Repo, error)
	publicURL string
	live      *atomic.Bool
}

// slackStatus shows a Slack thread's people what a route decided. Each thread keeps one message of its own: the card that
// asks which repository, which the start turns into the status of the task, and which its end edits. It is never
// posted twice, by two replicas, a redelivery or a restart. Everything it says is for the whole channel, but a note.
type slackStatus struct {
	poster  *slack.Poster
	store   statusStore
	allowed func(ctx context.Context) ([]domain.Repo, error)
	public  string
	live    *atomic.Bool
}

func newSlackStatus(c statusSetup) *slackStatus {
	live := c.live
	if live == nil {
		live = &atomic.Bool{}
	}
	return &slackStatus{
		poster: &slack.Poster{API: c.api, HTTP: &http.Client{Timeout: slackTimeout}, Token: c.botToken}, store: c.store,
		allowed: c.allowed, public: strings.TrimRight(c.publicURL, "/"), live: live,
	}
}

// portalSlackStatus is the portal's cards: the bot token is the secret slack, as the front's lookups use it.
func portalSlackStatus(svc *settings.Service, db statusStore, allowed func(context.Context) ([]domain.Repo, error), publicURL string) *slackStatus {
	return newSlackStatus(statusSetup{api: slack.API, botToken: orgSecret(svc, string(domain.NotifySlack)), store: db, allowed: allowed, publicURL: publicURL})
}

// withSlackCards gives the task service the watcher that edits a status when its task ends, off the call that moved the
// task through show, and gives back the cards.
func withSlackCards(tasks *task.Service, svc *settings.Service, db interface {
	statusStore
	taskThreads
}, allowed func(context.Context) ([]domain.Repo, error), publicURL string, show func(context.Context, func(context.Context)),
) (*task.Service, *slackStatus) {
	cards := portalSlackStatus(svc, db, allowed, publicURL)
	ends := slackEnds(db, cards)
	ends.show = show
	tasks.NotifyMoved(ends.moved)
	return tasks, cards
}

// slackEnds is the watcher of the tasks that end, with Slack as its one editor so far.
func slackEnds(db taskThreads, s *slackStatus) *endEdits {
	return newEndEdits(db, map[string]endEditor{string(slack.Source): s})
}

// Show shows a card, once. A card that cannot be shown is logged and costs the route nothing.
func (s *slackStatus) Show(ctx context.Context, c domain.Card) {
	ctx, cancel := context.WithTimeout(ctx, slackShowEvery)
	defer cancel()
	at, err := slack.PlaceOf(c.Thread.Ref)
	if err == nil {
		err = s.show(ctx, c, at)
	}
	if err != nil {
		slog.WarnContext(ctx, "slack: show a card", "thread", c.Thread.Ref, "kind", c.Kind, "err", err)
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

// kept stores the timestamp of the message a claim posted. A post Slack refused is given back, so a later try posts it; one
// that failed on the way may have been made, and stays claimed.
func (s *slackStatus) kept(ctx context.Context, k domain.ThreadKey, ts string, posted error) error {
	if posted != nil {
		if slack.NotPosted(posted) {
			return errors.Join(posted, s.store.ReleaseStatus(ctx, k))
		}
		return posted
	}
	if _, err := s.store.KeepStatus(ctx, k, ts); err != nil {
		return fmt.Errorf("keep the timestamp %s of thread %s: %w", ts, k.Ref, err)
	}
	return nil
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

// Active is whether the Slack link is up, which is when a portal with the app-level token has people in its threads.
func (s *slackStatus) Active() bool { return s.live.Load() }

// Edit makes the thread's status say how the task ended, once its message is known.
func (s *slackStatus) Edit(ctx context.Context, t domain.Task, th endedThread) {
	state, ended := endStates[t.State]
	at, err := slack.PlaceOf(th.key.Ref)
	switch {
	case th.status == "" || !ended:
		return
	case th.status == domain.StatusPosting:
		err = errLostStatus
	case err == nil:
		status := s.statusOf(t, "")
		status.State = state
		err = s.poster.EditStatus(ctx, at, th.status, status)
	}
	if err != nil {
		slog.WarnContext(ctx, "slack: edit a status at the task's end", "task", t.ID, "thread", th.key.Ref, "err", err)
	}
}

// endStates are how a task ends, and the word each says: done, stopped for a task cancelled or replaced, and failed for one
// that failed or whose ask nobody answered.
var endStates = map[domain.State]slack.StatusState{
	domain.Done: slack.StatusDone, domain.Failed: slack.StatusFailed, domain.Unanswered: slack.StatusFailed,
	domain.Cancelled: slack.StatusStopped, domain.Superseded: slack.StatusStopped,
}

// endedThread is the thread a task that ended was started on, and the timestamp of its status message.
type endedThread struct {
	key    domain.ThreadKey
	status string
}

// endEditor edits, for a surface, the message its thread kept of a task's start. Active says whether the surface is
// connected, so a portal with none looks nothing up.
type endEditor interface {
	Active() bool
	Edit(ctx context.Context, t domain.Task, th endedThread)
}

type taskThreads interface {
	ThreadOfTask(ctx context.Context, id domain.TaskID) (domain.ThreadKey, string, bool, error)
}

// endEdits is the one watcher of tasks that end. It finds the thread a task was started on and hands the task to the
// editor of that thread's surface, so a surface plugs in as an editor beside the others and not as a watcher.
type endEdits struct {
	find    func(ctx context.Context, t domain.Task) (endedThread, bool, error)
	editors map[string]endEditor
	// show runs an edit off its caller and keeps count of it; nil runs it on a wait group of the watcher's own.
	show func(ctx context.Context, fn func(context.Context))
	runs sync.WaitGroup
}

func newEndEdits(threads taskThreads, editors map[string]endEditor) *endEdits {
	find := func(ctx context.Context, t domain.Task) (endedThread, bool, error) {
		k, ref, found, err := threads.ThreadOfTask(ctx, t.ID)
		return endedThread{key: k, status: ref}, found, err //nolint:wrapcheck // the store names the task
	}
	return &endEdits{find: find, editors: editors}
}

func (e *endEdits) active() bool {
	for _, ed := range e.editors {
		if ed.Active() {
			return true
		}
	}
	return false
}

// moved is the task service's callback: a task that moved into an end is edited off its caller, so a slow surface never
// holds a task's move. A task that moved within its end, or not into one, is left.
func (e *endEdits) moved(ctx context.Context, t domain.Task, from domain.State) {
	if _, ended := endStates[t.State]; from == t.State || !ended || !e.active() {
		return
	}
	edit := func(ctx context.Context) {
		th, found, err := e.find(ctx, t)
		if err != nil {
			slog.WarnContext(ctx, "find the thread of an ended task", "task", t.ID, "err", err)
			return
		}
		if ed := e.editors[th.key.Surface]; found && ed != nil {
			ed.Edit(ctx, t, th)
		}
	}
	if e.show != nil {
		e.show(ctx, edit)
		return
	}
	e.runs.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), slackShowEvery)
		defer cancel()
		edit(ctx)
	})
}

// wait waits for the edits begun on the watcher's own wait group.
func (e *endEdits) wait() { e.runs.Wait() }
