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
	"github.com/IniZio/moor/internal/web"
)

// slackRetryMost is the longest Retry-After moor waits out for its one more try of a call Slack rate limited. Two calls
// of slackTimeout and this wait fit in the minute a show runs within; a longer wait is told on the task instead.
const slackRetryMost = 20 * time.Second

// statusSettles is how long a claim on a thread's status may hold no timestamp while its post is in flight: one call of
// slackTimeout, with the Retry-After moor waits out to spare. A claim older than that with none kept lost it.
const statusSettles = slackTimeout + slackRetryMost

// statusLooks is how often a card that found a post in flight on its thread looks whether it has settled.
const statusLooks = 250 * time.Millisecond

// statusStore keeps the message each thread has for its status as a claim, the same a reply's is: who posts it, when,
// and the timestamp of what was posted.
type statusStore interface {
	// ClaimStatus takes the right to post a thread's status, once; KeepStatus stores its timestamp; LoseStatus keeps a
	// post Slack may have made without saying; ReleaseStatus gives the claim back when Slack did not post.
	ClaimStatus(ctx context.Context, k domain.ThreadKey) (bool, error)
	KeepStatus(ctx context.Context, k domain.ThreadKey, ref string) (bool, error)
	LoseStatus(ctx context.Context, k domain.ThreadKey) error
	ReleaseStatus(ctx context.Context, k domain.ThreadKey) error
	StatusClaim(ctx context.Context, k domain.ThreadKey) (domain.ClaimRow, bool, error)
	// TellMissingStatus takes the one note that says a task's thread shows no status, and says whether this call took it.
	TellMissingStatus(ctx context.Context, id domain.TaskID) (bool, error)
	Load(ctx context.Context, id domain.TaskID) (domain.Task, error)
	// Thread reads the thread a task's line names its starter from, and NewestNote reads a task's newest note of a phase,
	// where its model host's usage limit is kept.
	Thread(ctx context.Context, k domain.ThreadKey) (domain.Thread, bool, error)
	// BoxRows reads the rows that tell where a task's Boxes are, for whether its Screen tab shows.
	BoxRows(ctx context.Context, id domain.TaskID) ([]domain.EventRow, error)
	// NamedTasks lists the tasks a thread's agent named, for the title and result its status shows.
	NamedTasks(ctx context.Context, session domain.TaskID) ([]domain.NamedTask, error)
	task.Events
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
	// byEmail says people sign in to moor by their email, which a Slack writer moor takes no request from is told.
	byEmail bool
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
	byEmail bool
	notes   taskNotes
	pause   func(ctx context.Context, d time.Duration) bool
	// now, when set, is the clock that tells a claim in flight from a lost one. Nil leaves it to the database's, which each
	// replica reads beside the claim, so replicas whose clocks differ agree.
	now func() time.Time
}

func newSlackStatus(c statusSetup) *slackStatus {
	return &slackStatus{
		poster: &slack.Poster{API: c.api, HTTP: &http.Client{Timeout: slackTimeout}, Token: c.botToken}, store: c.store,
		allowed: c.allowed, public: strings.TrimRight(c.publicURL, "/"), byEmail: c.byEmail, pause: wallClock{}.Wait,
	}
}

// portalSlackStatus is the portal's cards: the bot token is the secret slack, as the front's lookups use it.
func portalSlackStatus(svc *settings.Service, db statusStore, allowed func(context.Context) ([]domain.Repo, error), cfg config) *slackStatus {
	return newSlackStatus(statusSetup{api: slack.API, botToken: orgSecret(svc, string(domain.NotifySlack)), store: db, allowed: allowed, publicURL: cfg.publicURL, byEmail: cfg.signIn.mode == signInOIDC})
}

// withSlackCards gives the task service the watcher that edits a status when its task ends, and gives back the cards and
// what a route calls once it committed a change of a task's line. Each runs its calls to Slack through show, off its caller.
func withSlackCards(tasks *task.Service, svc *settings.Service, db interface {
	statusStore
	taskThreads
}, allowed func(context.Context) ([]domain.Repo, error), cfg config, show func(context.Context, func(context.Context)),
) (*task.Service, *slackStatus, func(context.Context, domain.Task)) {
	cards := portalSlackStatus(svc, db, allowed, cfg)
	cards.runner, cards.notes = show, tasks
	ends := slackEnds(db, cards)
	ends.runner = show
	watchTasks(tasks, ends)
	return tasks, cards, slackLines(db, cards)
}

// slackLines shows the status of a task on the Slack thread it was started on, for a route that changed what the task's
// line says in a transaction of its own, where the task service runs no watcher. A task of another surface is left.
func slackLines(threads taskThreads, s *slackStatus) func(context.Context, domain.Task) {
	return func(ctx context.Context, t domain.Task) {
		k, _, found, err := threads.ThreadOfTask(ctx, t.ID)
		if err != nil {
			slog.WarnContext(ctx, "slack: find the thread of a task whose line changed", "task", t.ID, "err", err)
			return
		}
		if found && k.Surface == string(slack.Source) {
			s.Refresh(ctx, k, t.ID)
		}
	}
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
			s.toldMissing(ctx, c.Task, err)
		}
	})
}

// Refresh shows the status of a task on thread k again, off its caller, as its line changed. A thread with no status
// gets one. One that has a status that could not be edited keeps the old one, which is logged and not told on the task:
// the note says the thread shows none, and a mention of moor would not edit it.
func (s *slackStatus) Refresh(ctx context.Context, k domain.ThreadKey, id domain.TaskID) {
	s.run(ctx, func(ctx context.Context) {
		at, err := slack.PlaceOf(k.Ref)
		if err == nil {
			c := domain.Card{Kind: domain.CardStatus, Thread: k, Task: id}
			err = s.retried(ctx, func(ctx context.Context) error { return s.show(ctx, c, at) })
		}
		if err == nil {
			return
		}
		slog.WarnContext(ctx, "slack: show a status again", "thread", k.Ref, "task", id, "err", err)
		if !s.hasStatus(ctx, k) {
			s.toldMissing(ctx, id, err)
		}
	})
}

// hasStatus says whether the thread's message has a timestamp kept, so a status was posted there. An error reading it
// says yes, so that a failed read tells the task nothing.
func (s *slackStatus) hasStatus(ctx context.Context, k domain.ThreadKey) bool {
	row, found, err := s.store.StatusClaim(ctx, k)
	return err != nil || (found && row.At != "" && row.At != domain.ClaimLostMark)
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

// The notes a task is told of what its thread does not show. A status Slack refused to post is posted by the next
// mention in the thread, as its claim was given back. An end's edit Slack refused leaves the line as it was: a mention
// reopens the task, and the line then shows where it is, never how it ended.
const (
	noStatus     = "The Slack thread shows no status, as "
	postAgain    = ". Mention moor in the thread to post it again."
	noEnd        = "The Slack status does not say how the task ended, as "
	stillEarlier = ". It still shows the task as it was before it ended."
)

// whyNot is why the thread does not show what it should: Slack did not take the call, then then; or the thread's
// message was lost, so nothing posts it. Empty for any other error, which tells the task nothing.
func whyNot(err error, then string) string {
	if errors.Is(err, errLostStatus) {
		return slack.ReplyStale + ", and moor keeps one message per thread."
	}
	if o := slack.OutcomeOf("", err); o.Sent == slack.NotPosted {
		return o.Reason + then
	}
	return ""
}

// toldMissing tells the task once that its thread shows no status, and why. The note's row in the store is taken first,
// so a later try that fails, here or on another replica, tells nothing more.
func (s *slackStatus) toldMissing(ctx context.Context, id domain.TaskID, err error) {
	why := whyNot(err, postAgain)
	if s.notes == nil || id == "" || why == "" {
		return
	}
	first, err := s.store.TellMissingStatus(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "slack: take the note of a missing status", "task", id, "err", err)
	}
	if first {
		s.told(ctx, id, noStatus+why)
	}
}

// told puts text on the task, the note of what its thread does not show.
func (s *slackStatus) told(ctx context.Context, id domain.TaskID, text string) {
	if s.notes == nil || id == "" {
		return
	}
	if _, err := s.notes.RecordNote(ctx, id, text); err != nil {
		slog.WarnContext(ctx, "slack: tell the task what its status does not show", "task", id, "err", err)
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

// started turns the thread's message into the status of its task, or posts the status when the thread has none. A
// card of the thread in flight is waited for, so the status edits the message it posts. A thread whose message was lost
// gets nothing more. The task is read once the claim is known, so a status shown after the task ended says its end.
func (s *slackStatus) started(ctx context.Context, c domain.Card, at slack.Place) error {
	for {
		won, err := s.store.ClaimStatus(ctx, c.Thread)
		if err != nil {
			return err //nolint:wrapcheck // the store names the thread
		}
		claim, found := domain.Claim{State: domain.ClaimWon}, true
		if !won {
			if claim, found, err = s.settled(ctx, c.Thread); err != nil {
				return err
			}
		}
		if found {
			return s.startedAs(ctx, c, at, claim)
		}
	}
}

// startedAs shows the status of c's task on its thread as claim finds it: posted under this card's claim, edited into
// the thread's message, or not at all when that message was lost.
func (s *slackStatus) startedAs(ctx context.Context, c domain.Card, at slack.Place, claim domain.Claim) error {
	if claim.State != domain.ClaimWon && claim.State != domain.ClaimPosted {
		return errLostStatus
	}
	t, err := s.store.Load(ctx, c.Task)
	if err != nil {
		err = fmt.Errorf("load task %s: %w", c.Task, err)
		if claim.State == domain.ClaimWon {
			err = errors.Join(err, s.store.ReleaseStatus(ctx, c.Thread))
		}
		return err
	}
	if claim.State == domain.ClaimPosted {
		return s.editStatus(ctx, at, claim.At, t, c.Thread)
	}
	ts, err := s.poster.PostStatus(ctx, at, s.statusOf(ctx, t, c.Thread))
	return s.kept(ctx, c.Thread, ts, err)
}

// editStatus edits the thread's message at ts to say the state of t, then reads the task again after each edit and edits
// once more while it moved on and its line changed meanwhile: an edit that read the task before it moved, a correction
// too, can reach Slack after the edit of that move, and the reading after its own edit finds the move, so the last
// write to the thread is made from the newest state. It edits the one message and posts nothing, and each edit past the
// first follows a newer version of the task, so it ends once the task stops moving.
func (s *slackStatus) editStatus(ctx context.Context, at slack.Place, ts string, t domain.Task, k domain.ThreadKey) error {
	sent := s.statusOf(ctx, t, k)
	for {
		if err := s.poster.EditStatus(ctx, at, ts, sent); err != nil {
			return err //nolint:wrapcheck // the poster names the call
		}
		latest, err := s.store.Load(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("load task %s after its status edit: %w", t.ID, err)
		}
		if latest.Version <= t.Version {
			return nil
		}
		again := s.statusOf(ctx, latest, k)
		if again == sent {
			return nil
		}
		t, sent = latest, again
	}
}

// settled is the claim on a thread's status once no post is in flight under it, here or on another replica, and whether
// there is one: none when its holder gave it back. A claim with no timestamp is in flight until statusSettles has passed
// since it was taken, and lost after.
func (s *slackStatus) settled(ctx context.Context, k domain.ThreadKey) (domain.Claim, bool, error) {
	for {
		row, found, err := s.store.StatusClaim(ctx, k)
		if err != nil || !found {
			return domain.Claim{}, found, err //nolint:wrapcheck // the store names the thread
		}
		if c := row.Within(s.at(row), statusSettles); c.State != domain.ClaimPosting {
			return c, true, nil
		}
		if !s.pause(ctx, statusLooks) {
			return domain.Claim{}, true, fmt.Errorf("wait for the post in flight on thread %s: %w", k.Ref, context.Cause(ctx))
		}
	}
}

// at is the time a claim is judged at: the database's when it was read, unless a clock is set.
func (s *slackStatus) at(row domain.ClaimRow) time.Time {
	if s.now != nil {
		return s.now()
	}
	return row.ReadAt
}

var errLostStatus = errors.New("the thread's message may have been posted and its timestamp was lost, so it is not posted again")

// kept stores the timestamp of the message a claim posted. A post Slack did not make, refused or rate limited, is given
// back, so a later try posts it; one Slack may have made, or whose timestamp could not be stored, is kept as lost.
func (s *slackStatus) kept(ctx context.Context, k domain.ThreadKey, ts string, posted error) error {
	switch slack.OutcomeOf(ts, posted).Sent {
	case slack.Posted:
		if _, err := s.store.KeepStatus(ctx, k, ts); err != nil {
			return errors.Join(fmt.Errorf("keep the timestamp %s of thread %s: %w", ts, k.Ref, err), s.store.LoseStatus(ctx, k))
		}
		return nil
	case slack.NotPosted:
		return errors.Join(posted, s.store.ReleaseStatus(ctx, k))
	case slack.Unknown:
	}
	return errors.Join(posted, s.store.LoseStatus(ctx, k))
}

// note says something to one person in the thread. A refused start that lacks an agent key says where to add it, a note
// about a task links its page, and one to a writer moor takes no request from says why and the step that exists.
func (s *slackStatus) note(ctx context.Context, c domain.Card, at slack.Place) error {
	if c.Who == "" {
		return nil
	}
	text := c.Text
	if c.Refusal != "" {
		text = domain.SaidRefusedNote(c.Refusal, s.public, s.byEmail)
	}
	if c.Key != "" && s.public != "" {
		text = strings.TrimSuffix(text, ".") + ". Add it in moor: <" + s.public + "/settings/keys?set=" + url.QueryEscape(c.Key) + ">."
	}
	if c.Task != "" && s.public != "" {
		text += " Open it in moor: <" + s.public + "/tasks/" + url.PathEscape(string(c.Task)) + ">."
	}
	return s.poster.Whisper(ctx, at, c.Who, text) //nolint:wrapcheck // the poster names the call
}

// statusOf is the status line of a task on thread k, the first post's and every edit's: its repository, what its starter
// asked, where the task is, whose key it runs on and what it may do there, or how it ended once it did.
func (s *slackStatus) statusOf(ctx context.Context, t domain.Task, k domain.ThreadKey) slack.Status {
	_, own := t.KeyHolder()
	starter := s.starterOf(ctx, t, k)
	link := ""
	if s.public != "" {
		link = s.public + "/tasks/" + url.PathEscape(string(t.ID))
	}
	repo, access := t.Repo, accessOf(t)
	if t.OwnsNoRepo {
		repo, access = domain.Repo{}, ""
	}
	return s.withNamed(ctx, t, slack.Status{
		Words: domain.ThreadLine(t, s.factsOf(ctx, t)), Ended: !t.State.Live(), Repo: repo, Title: titleOf(domain.PromptText(t.Prompt)),
		Starter: starter, OwnKey: own && starter != "", Access: access, Watch: s.watchOf(ctx, t), Link: link,
	})
}

// watchOf is the address of t's Screen tab while the task lives and the tab shows, as the task page decides it: the task
// has a Box, or has not started. A task that has not started needs no read; any other live one reads its Box rows, one
// query for the status line it is about to edit. A failed read leaves the link out, since a link to a tab the page does
// not show would lead nowhere.
func (s *slackStatus) watchOf(ctx context.Context, t domain.Task) string {
	if s.public == "" || !t.State.Live() {
		return ""
	}
	if !t.State.NotStarted() {
		rows, err := s.store.BoxRows(ctx, t.ID)
		if err != nil {
			slog.WarnContext(ctx, "slack: read the Boxes of a task for its status", "task", t.ID, "err", err)
			return ""
		}
		if len(domain.BoxStatesOf(rows)) == 0 {
			return ""
		}
	}
	return s.public + web.ScreenPath(url.PathEscape(string(t.ID)))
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
