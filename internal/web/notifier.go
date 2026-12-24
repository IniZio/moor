package web

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// PushMessage is what a person's browser shows: a title, a line and the page it opens.
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// PushSender delivers a message to every browser a person subscribed.
type PushSender interface {
	Send(ctx context.Context, p domain.Person, m PushMessage) error
}

// Sights reads what a person sees as last read, the same sight a request of theirs carries.
type Sights interface {
	SightOf(ctx context.Context, p domain.Person) (domain.Sight, error)
}

// Announcer tells a repository's channel what an ended task found, once the notifier claims its end.
type Announcer interface {
	Ended(ctx context.Context, t domain.Task) error
}

// Notifier tells people of each ask made and each task ended, once, through send.
type Notifier struct {
	s    *server
	send PushSender
}

func NewNotifier(deps Deps, send PushSender) *Notifier {
	return &Notifier{s: &server{deps: deps}, send: send}
}

// Run tells people every interval until ctx ends.
func (n *Notifier) Run(ctx context.Context, every time.Duration) {
	for {
		if err := n.Once(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("notify", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Once tells people of what has not been told yet.
func (n *Notifier) Once(ctx context.Context) error {
	notices, err := n.s.deps.Notify.ClaimNotices(ctx)
	for _, c := range notices {
		if c.Ask != nil && c.Ask.Taskless() {
			n.tellTaskless(ctx, *c.Ask)
			continue
		}
		t, err := n.s.deps.Tasks.Load(ctx, c.Task)
		if err != nil {
			continue
		}
		if c.Ask != nil {
			n.tellAsk(ctx, t, *c.Ask)
		} else if t.Ended() {
			n.tellEnd(ctx, t)
			n.announce(ctx, t)
		}
	}
	return err //nolint:wrapcheck // the store names it
}

func (n *Notifier) tellEnd(ctx context.Context, t domain.Task) {
	aud, _, err := n.s.audience(ctx, []domain.Task{t})
	if err != nil {
		return
	}
	for _, p := range aud.Involved(t) {
		n.push(ctx, t, p, PushMessage{Title: taskTitle(t), Body: "ended: " + t.State.String(), URL: "/tasks/" + string(t.ID)})
	}
}

// announce tells the channel of t's repository what t found. The claim of its end is the once, so a failed post is
// logged and not tried again.
func (n *Notifier) announce(ctx context.Context, t domain.Task) {
	if n.s.deps.Announce == nil {
		return
	}
	if err := n.s.deps.Announce.Ended(ctx, t); err != nil {
		slog.Warn("notify: announce to the repository's channel", "task", t.ID, "err", err)
	}
}

func (n *Notifier) tellAsk(ctx context.Context, t domain.Task, a domain.Ask) {
	if a.Kind == domain.AskQuestion && !a.Open() {
		return
	}
	aud, _, err := n.s.audience(ctx, []domain.Task{t})
	if err != nil {
		return
	}
	reach := aud.AskTo(t, a)
	for _, r := range reach.To {
		body := "asks: " + domain.FirstQuestion(a.Text)
		switch {
		case a.Spec != nil:
			body = specNoun(a.Spec.Kind()) + " change for you: " + domain.FirstLine(a.Text)
		case a.Revert():
			body = "held-out lost, revert for you: " + a.Branch
		case a.Kind == domain.AskPropose:
			body = "home change for you: " + a.Branch
		case reach.Personal(r.Person):
			body = "asks you: " + domain.FirstQuestion(a.Text)
		}
		n.push(ctx, t, r.Person, PushMessage{Title: taskTitle(t) + " #" + string(t.ID), Body: body, URL: "/tasks/" + string(t.ID) + "#ask-" + strconv.FormatInt(a.ID, 10)})
	}
}

// tellTaskless tells those TasklessTo names, whom the Inbox shows the proposal to: it has no repository to narrow them.
func (n *Notifier) tellTaskless(ctx context.Context, a domain.Ask) {
	if !a.Open() {
		return
	}
	aud, _, err := n.s.audience(ctx, nil)
	if err != nil {
		return
	}
	m := PushMessage{
		Title: tasklessDocOf(a).Title,
		Body:  specNoun(a.Spec.Kind()) + " change for you: " + domain.FirstLine(a.Text),
		URL:   "/inbox?item=" + itemKey(domain.InboxItem{Ask: &a}),
	}
	for _, r := range aud.TasklessTo(a).To {
		if err := n.send.Send(ctx, r.Person, m); err != nil {
			slog.Warn("notify: push", "person", r.Person, "err", err)
		}
	}
}

// push sends m about t to p when p sees t's repository, as their Inbox shows t only then.
func (n *Notifier) push(ctx context.Context, t domain.Task, p domain.Person, m PushMessage) {
	if !n.sees(ctx, p, t.Repo) {
		return
	}
	if err := n.send.Send(ctx, p, m); err != nil {
		slog.Warn("notify: push", "person", p, "err", err)
	}
}

func (n *Notifier) sees(ctx context.Context, p domain.Person, repo domain.Repo) bool {
	if n.s.deps.Sights == nil {
		return true
	}
	sight, err := n.s.deps.Sights.SightOf(ctx, p)
	if err != nil {
		slog.Warn("notify: read what a person sees", "person", p, "err", err)
		return false
	}
	return sight.Sees(repo)
}
